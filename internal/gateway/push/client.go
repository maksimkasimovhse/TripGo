package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/maksimkasimovhse/TripGo/internal/generated/push/v1"
)

type Client struct {
	conn     *grpc.ClientConn
	client   pushv1.PushServiceClient
	timeout  time.Duration
	logger   *slog.Logger
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

func New(addr string, timeout time.Duration, logger *slog.Logger, tracer trace.Tracer, meter metric.Meter) (*Client, error) {
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create push gRPC duration metric: %w", err)
	}

	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		return nil, fmt.Errorf("create push gRPC client: %w", err)
	}

	return &Client{
		conn:     conn,
		client:   pushv1.NewPushServiceClient(conn),
		timeout:  timeout,
		logger:   logger,
		tracer:   tracer,
		duration: duration,
	}, nil
}

func (c *Client) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	const method = "SendPush"
	ctx, span := c.tracer.Start(ctx, "tripgo.push.v1.PushService/"+method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	headers := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, headers)
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	for key, value := range headers {
		md.Set(key, value)
	}
	ctx = metadata.NewOutgoingContext(ctx, md)

	started := time.Now()
	_, err := c.client.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	attrs := []attribute.KeyValue{
		attribute.String("rpc.method", method),
		attribute.Int("rpc.grpc.status_code", int(code)),
	}
	span.SetAttributes(attrs...)
	c.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, code.String())
		c.logger.WarnContext(ctx, "push gRPC call failed", "grpc_code", code.String(), "trip_id", tripID, "error", err)
		return fmt.Errorf("send position push: %w", err)
	}
	return nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}
