package middleware_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/middleware"
)

type tripService struct {
	tripv1.UnimplementedTripServiceServer
}

func (tripService) GetTrip(_ context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	if req.GetTripId() == "panic" {
		panic("private failure")
	}
	return &tripv1.Trip{Id: req.GetTripId()}, nil
}

func TestUnaryInterceptors(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	recorder := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test")
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	interceptors, err := middleware.Unary(logger, tracer, meter)
	if err != nil {
		t.Fatal(err)
	}
	client := newTripClient(t, interceptors)
	ctx, parent := tracer.Start(t.Context(), "client")
	defer parent.End()
	headers := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, headers)
	ctx = metadata.NewOutgoingContext(ctx, metadata.New(headers))

	if _, err := client.GetTrip(ctx, &tripv1.GetTripRequest{TripId: "panic"}); status.Code(err) != codes.Internal ||
		status.Convert(err).Message() != "internal server error" {
		t.Fatalf("panic response = %v, want sanitized Internal", err)
	}
	trip, err := client.GetTrip(ctx, &tripv1.GetTripRequest{TripId: "ok"})
	if err != nil || trip.GetId() != "ok" {
		t.Fatalf("request after panic = %v, %v", trip, err)
	}
	assertServerLogs(t, &logs)
	assertServerMetrics(t, reader)

	spans := recorder.Ended()
	if len(spans) != 2 {
		t.Fatalf("recorded %d server spans, want 2", len(spans))
	}
	for _, span := range spans {
		if span.SpanKind() != trace.SpanKindServer || !span.Parent().IsRemote() ||
			span.Parent().SpanID() != parent.SpanContext().SpanID() ||
			span.SpanContext().TraceID() != parent.SpanContext().TraceID() {
			t.Errorf("unexpected server span: %s, parent %v", span.Name(), span.Parent())
		}
	}
}

func newTripClient(t *testing.T, interceptors []grpc.UnaryServerInterceptor) tripv1.TripServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.ChainUnaryInterceptor(interceptors...))
	tripv1.RegisterTripServiceServer(server, tripService{})
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	})
	conn, err := grpc.NewClient("passthrough:///test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	return tripv1.NewTripServiceClient(conn)
}

func assertServerLogs(t *testing.T, logs *bytes.Buffer) {
	t.Helper()
	for _, field := range []string{"private failure", "grpc_code=Internal", "grpc_code=OK", "tripgo.trip.v1.TripService/GetTrip"} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing %q in logs: %s", field, logs.String())
		}
	}
}

func assertServerMetrics(t *testing.T, reader *sdkmetric.ManualReader) {
	t.Helper()
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	if len(metrics.ScopeMetrics) != 1 || len(metrics.ScopeMetrics[0].Metrics) != 1 {
		t.Fatalf("unexpected metrics: %+v", metrics)
	}
	histogram := metrics.ScopeMetrics[0].Metrics[0]
	data, ok := histogram.Data.(metricdata.Histogram[float64])
	if histogram.Name != "rpc.server.duration" || !ok || len(data.DataPoints) != 2 {
		t.Fatalf("unexpected histogram: %+v", histogram)
	}
	counts := make(map[int64]uint64)
	for _, point := range data.DataPoints {
		code, exists := point.Attributes.Value("rpc.grpc.status_code")
		if !exists {
			t.Fatal("metric has no gRPC code")
		}
		counts[code.AsInt64()] = point.Count
	}
	if counts[int64(codes.OK)] != 1 || counts[int64(codes.Internal)] != 1 {
		t.Errorf("counts by gRPC code = %v", counts)
	}
}
