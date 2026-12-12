package push

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/maksimkasimovhse/TripGo/internal/generated/push/v1"
)

type pushServer struct {
	pushv1.UnimplementedPushServiceServer
	send func(context.Context, *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error)
}

func (s pushServer) SendPush(ctx context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	return s.send(ctx, req)
}

func startPushServer(t *testing.T, handler pushServer) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pushv1.RegisterPushServiceServer(server, handler)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Errorf("serve push: %v", err)
		}
	})
	return listener.Addr().String()
}

func TestRequestPosition(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			driverID, tripID := uuid.New(), uuid.New()
			tracer := sdktrace.NewTracerProvider().Tracer("test")
			ctx, parent := tracer.Start(t.Context(), "worker")
			defer parent.End()
			reader := sdkmetric.NewManualReader()
			meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))

			addr := startPushServer(t, pushServer{send: func(ctx context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
				if _, err := uuid.Parse(req.GetRequestId()); err != nil {
					t.Errorf("request_id: %v", err)
				}
				if req.GetRecipientId() != driverID.String() || req.GetData()["trip_id"] != tripID.String() ||
					req.GetKind() != pushv1.PushKind_PUSH_KIND_REQUEST_POSITION {
					t.Errorf("unexpected request: %v", req)
				}
				headers, _ := metadata.FromIncomingContext(ctx)
				traceParent := headers.Get("traceparent")
				if len(traceParent) != 1 || !strings.Contains(traceParent[0], parent.SpanContext().TraceID().String()) {
					t.Errorf("traceparent = %v", traceParent)
				}
				if code != codes.OK {
					return nil, status.Error(code, "push rejected")
				}
				return &pushv1.SendPushResponse{MessageId: "accepted"}, nil
			}})
			client, err := New(addr, time.Second, logger, tracer, meter)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := client.Close(); err != nil {
					t.Error(err)
				}
			})

			if err := client.RequestPosition(ctx, driverID, tripID); status.Code(err) != code {
				t.Fatalf("RequestPosition error = %v, want %v", err, code)
			}
			if code != codes.OK && !strings.Contains(logs.String(), "grpc_code="+code.String()) {
				t.Errorf("missing gRPC code in logs: %s", logs.String())
			}

			var metrics metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &metrics); err != nil {
				t.Fatal(err)
			}
			if len(metrics.ScopeMetrics) != 1 || len(metrics.ScopeMetrics[0].Metrics) != 1 {
				t.Fatalf("unexpected metrics: %+v", metrics)
			}
			histogram := metrics.ScopeMetrics[0].Metrics[0]
			data, ok := histogram.Data.(metricdata.Histogram[float64])
			if !ok {
				t.Fatalf("unexpected metric type: %T", histogram.Data)
			}
			points := data.DataPoints
			want := attribute.NewSet(attribute.String("rpc.method", "SendPush"), attribute.Int("rpc.grpc.status_code", int(code)))
			if histogram.Name != "rpc.client.duration" || len(points) != 1 ||
				points[0].Count != 1 || !points[0].Attributes.Equals(&want) {
				t.Fatalf("unexpected histogram: %+v", histogram)
			}
		})
	}
}

func TestRequestPositionTimesOut(t *testing.T) {
	addr := startPushServer(t, pushServer{send: func(ctx context.Context, _ *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	client, err := New(addr, 100*time.Millisecond, slog.New(slog.DiscardHandler),
		tracenoop.NewTracerProvider().Tracer("test"), metricnoop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := client.RequestPosition(ctx, uuid.New(), uuid.New()); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("RequestPosition error = %v, want DeadlineExceeded", err)
	}
	if ctx.Err() != nil {
		t.Fatal("request used up the parent deadline")
	}
}
