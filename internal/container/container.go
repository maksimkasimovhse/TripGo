package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	kafkago "github.com/segmentio/kafka-go"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"github.com/maksimkasimovhse/TripGo/internal/config"
	"github.com/maksimkasimovhse/TripGo/internal/consumer/tripcommands"
	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/gateway/push"
	api "github.com/maksimkasimovhse/TripGo/internal/generated"
	tripv1 "github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	grpcmiddleware "github.com/maksimkasimovhse/TripGo/internal/grpc/middleware"
	tripgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip"
	creategrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/create"
	finishgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/finish"
	getgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/get"
	positionsgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/positions"
	httpmiddleware "github.com/maksimkasimovhse/TripGo/internal/http/middleware"
	triphttp "github.com/maksimkasimovhse/TripGo/internal/http/trip"
	createhttp "github.com/maksimkasimovhse/TripGo/internal/http/trip/create"
	finishhttp "github.com/maksimkasimovhse/TripGo/internal/http/trip/finish"
	gethttp "github.com/maksimkasimovhse/TripGo/internal/http/trip/get"
	positionhttp "github.com/maksimkasimovhse/TripGo/internal/http/trip/positions"
	"github.com/maksimkasimovhse/TripGo/internal/infra/kafka"
	"github.com/maksimkasimovhse/TripGo/internal/infra/postgres"
	"github.com/maksimkasimovhse/TripGo/internal/infra/postgres/transaction"
	"github.com/maksimkasimovhse/TripGo/internal/infra/telemetry"
	repository "github.com/maksimkasimovhse/TripGo/internal/repository/trip"
	"github.com/maksimkasimovhse/TripGo/internal/usecase/idempotency"
	createuc "github.com/maksimkasimovhse/TripGo/internal/usecase/trip/create"
	finishuc "github.com/maksimkasimovhse/TripGo/internal/usecase/trip/finish"
	getuc "github.com/maksimkasimovhse/TripGo/internal/usecase/trip/get"
	positionuc "github.com/maksimkasimovhse/TripGo/internal/usecase/trip/positions"
	positionworker "github.com/maksimkasimovhse/TripGo/internal/worker/positions"
)

type Container struct {
	Server     *http.Server
	GRPCServer *grpc.Server
	positions  *positionworker.Pool
	push       *push.Client
	broker     *kafka.Broker
	events     *kafkago.Writer
	dlq        *kafkago.Writer
	commands   *kafka.Consumer
	pool       *pgxpool.Pool
	tracing    *sdktrace.TracerProvider
	metrics    *sdkmetric.MeterProvider
}

func New(ctx context.Context, logger *slog.Logger, cfgEnv *config.Config) (Container, error) {
	tracing, err := telemetry.NewTracing(ctx, logger)
	if err != nil {
		return Container{}, fmt.Errorf("initialize tracing: %w", err)
	}

	resources := Container{tracing: tracing}
	ready := false
	defer func() {
		if ready {
			return
		}
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfgEnv.ShutdownTimeout)
		defer cancel()
		if err := resources.Close(shutdownCtx); err != nil {
			logger.ErrorContext(shutdownCtx, "telemetry shutdown failed", "error", err)
		}
	}()

	resources.metrics, err = telemetry.NewMetrics(ctx)
	if err != nil {
		return Container{}, fmt.Errorf("initialize metrics: %w", err)
	}
	pool, err := postgres.NewPool(ctx, cfgEnv, tracing, resources.metrics)
	if err != nil {
		return Container{}, fmt.Errorf("initialize postgres: %w", err)
	}
	resources.pool = pool

	tripRepo := repository.NewTripRepository(pool, cfgEnv.QueryTimeout)
	historyRepo := repository.NewStatusHistoryRepository(pool, cfgEnv.QueryTimeout)
	idempotencyKeyRepo := repository.NewIdempotencyKeyRepository(pool, cfgEnv.QueryTimeout)
	tripMetrics, err := telemetry.NewTripMetrics(resources.metrics)
	if err != nil {
		return Container{}, err
	}
	if err := telemetry.ObserveActiveTrips(resources.metrics, tripRepo.CountActive, logger); err != nil {
		return Container{}, err
	}

	txm := transaction.New(pool, pgx.ReadCommitted, cfgEnv.QueryTimeout)

	createUC := createuc.New(logger, txm, tripRepo, historyRepo, tripMetrics.Created, tripRepo)
	getUC := getuc.New(tripRepo)
	var publisher interface {
		PublishTripCompleted(context.Context, trip.Trip) error
	}
	if len(cfgEnv.BrokerBrokers) > 0 {
		resources.broker = kafka.NewBroker(cfgEnv.BrokerBrokers, cfgEnv.BrokerAdvertisedAddr)
		resources.events = resources.broker.NewWriter(cfgEnv.TripEventsTopic)
		publisher, err = kafka.NewTripCompletedPublisher(resources.events, cfgEnv.TripEventsTopic, resources.metrics.Meter("tripgo/kafka"))
		if err != nil {
			return Container{}, err
		}
	}
	finishUC := finishuc.New(logger, txm, tripRepo, historyRepo, tripMetrics.Completed, publisher)
	idempotencyUC := idempotency.New(idempotencyKeyRepo)

	createHandler := createhttp.New(logger, &createUC)
	finishHandler := finishhttp.New(logger, &finishUC)
	getHandler := gethttp.New(logger, &getUC)

	h := triphttp.New(logger, createHandler, finishHandler, getHandler, pool, cfgEnv.QueryTimeout)

	meter := resources.metrics.Meter("tripgo/positions")
	saved, err := meter.Int64Counter("tripgo.positions.saved")
	if err != nil {
		return Container{}, err
	}
	workerMetrics, err := positionworker.NewMetrics(meter)
	if err != nil {
		return Container{}, err
	}
	resources.push, err = push.New(cfgEnv.PushGRPCAddr, cfgEnv.PushRequestTimeout, logger,
		tracing.Tracer("tripgo/push"), resources.metrics.Meter("tripgo/push"))
	if err != nil {
		return Container{}, err
	}
	workers := positionworker.New(positionworker.Config{
		Workers: cfgEnv.PositionWorkers, QueueSize: cfgEnv.PositionQueueSize,
		BatchSize: cfgEnv.PositionScanBatchSize, Priority: cfgEnv.PositionPriority,
		StaleAfter: cfgEnv.PositionStaleAfter, Timeout: cfgEnv.PushRequestTimeout,
	}, tripRepo, resources.push, logger, tracing.Tracer("tripgo/positions"), workerMetrics)
	positionsUC := positionuc.New(tripRepo, txm, workers, saved, time.Now)
	h.SetPositions(positionhttp.New(logger, positionsUC))

	decorator := httpmiddleware.NewWithIdempotency(logger,
		h,
		&idempotencyUC,
		&getUC,
	)

	router := chi.NewRouter()
	metricsMiddleware, err := httpmiddleware.Metrics(router, resources.metrics)
	if err != nil {
		return Container{}, err
	}
	router.Use(httpmiddleware.Recover(logger), httpmiddleware.Tracing(tracing), httpmiddleware.RequestLogging(logger), metricsMiddleware)
	api.HandlerWithOptions(decorator,
		api.ChiServerOptions{
			BaseRouter:       router,
			ErrorHandlerFunc: triphttp.ParamErrorHandler(logger),
		})

	srv := &http.Server{
		Addr:              cfgEnv.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: cfgEnv.ReadHeaderTimeout,
		ReadTimeout:       cfgEnv.ReadTimeout,
		WriteTimeout:      cfgEnv.WriteTimeout,
		IdleTimeout:       cfgEnv.IdleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	interceptors, err := grpcmiddleware.Unary(logger, tracing.Tracer("tripgo/grpc"), resources.metrics.Meter("tripgo/grpc"))
	if err != nil {
		return Container{}, err
	}
	resources.GRPCServer = grpc.NewServer(grpc.ChainUnaryInterceptor(interceptors...))
	grpcHandler := tripgrpc.New(
		creategrpc.New(&createUC),
		getgrpc.New(&getUC),
		finishgrpc.New(&finishUC),
		positionsgrpc.New(positionsUC),
	)
	tripv1.RegisterTripServiceServer(resources.GRPCServer, grpcHandler)

	healthServer := health.NewServer()
	healthv1.RegisterHealthServer(resources.GRPCServer, healthServer)
	reflection.Register(resources.GRPCServer)

	if len(cfgEnv.BrokerBrokers) > 0 {
		resources.dlq = resources.broker.NewWriter(cfgEnv.TripCommandsDLQTopic)
		meter := resources.metrics.Meter("tripgo/kafka")
		if err := resources.broker.ObserveConsumerLag(cfgEnv.ConsumerGroup, cfgEnv.TripCommandsTopic, meter, logger); err != nil {
			return Container{}, err
		}
		handler, err := tripcommands.New(&createUC, resources.dlq, logger, meter)
		if err != nil {
			return Container{}, err
		}
		resources.commands, err = resources.broker.StartConsumer(cfgEnv.ConsumerGroup, cfgEnv.TripCommandsTopic, handler.Handle, logger)
		if err != nil {
			return Container{}, err
		}
	}
	resources.Server = srv
	workers.Start(context.WithoutCancel(ctx), positionworker.NewTicker(cfgEnv.PositionCheckInterval))
	resources.positions = workers
	ready = true
	return resources, nil
}

func (c *Container) Close(ctx context.Context) error {
	var consumerErr error
	if c.commands != nil {
		consumerErr = c.commands.Stop(ctx)
	}
	var dlqErr error
	if c.dlq != nil {
		dlqErr = c.dlq.Close()
	}
	var workerErr error
	if c.positions != nil {
		workerErr = c.positions.Stop(ctx)
	}
	var pushErr error
	if c.push != nil {
		pushErr = c.push.Close()
	}
	var eventsErr error
	if c.events != nil {
		eventsErr = c.events.Close()
	}
	var metricsErr error
	if c.metrics != nil {
		metricsErr = c.metrics.Shutdown(ctx)
	}
	if c.broker != nil {
		c.broker.Close()
	}
	var poolErr error
	if c.pool != nil {
		closed := make(chan struct{})
		go func() {
			c.pool.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-ctx.Done():
			poolErr = ctx.Err()
		}
	}
	return errors.Join(consumerErr, dlqErr, workerErr, pushErr, eventsErr, metricsErr, poolErr, c.tracing.Shutdown(ctx))
}
