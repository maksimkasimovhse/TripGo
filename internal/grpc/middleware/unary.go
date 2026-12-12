package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func Unary(logger *slog.Logger, tracer trace.Tracer, meter metric.Meter) ([]grpc.UnaryServerInterceptor, error) {
	duration, err := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create gRPC server duration metric: %w", err)
	}

	return []grpc.UnaryServerInterceptor{
		tracing(tracer),
		requestLogging(logger),
		requestMetrics(duration),
		recoverPanic(logger),
	}, nil
}

func tracing(tracer trace.Tracer) grpc.UnaryServerInterceptor {
	propagator := propagation.TraceContext{}
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		headers := propagation.MapCarrier{}
		for _, key := range propagator.Fields() {
			if values := metadata.ValueFromIncomingContext(ctx, key); len(values) > 0 {
				headers.Set(key, values[0])
			}
		}
		ctx = propagator.Extract(ctx, headers)
		method := strings.TrimPrefix(info.FullMethod, "/")
		ctx, span := tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attribute.String("rpc.method", method)))
		defer span.End()

		resp, err := next(ctx, req)
		code := status.Code(err)
		span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
		if code == codes.Internal {
			span.SetStatus(otelcodes.Error, code.String())
		}
		return resp, err
	}
}

func requestLogging(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := next(ctx, req)
		logger.InfoContext(ctx, "gRPC request handled", "method", strings.TrimPrefix(info.FullMethod, "/"),
			"grpc_code", status.Code(err).String(), "duration_ms", time.Since(start).Milliseconds())
		return resp, err
	}
}

func requestMetrics(duration metric.Float64Histogram) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := next(ctx, req)
		duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", strings.TrimPrefix(info.FullMethod, "/")),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))
		return resp, err
	}
}

func recoverPanic(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.ErrorContext(ctx, "gRPC handler panicked", "method", strings.TrimPrefix(info.FullMethod, "/"),
					"panic", recovered, "stack", string(debug.Stack()))
				err = status.Error(codes.Internal, "internal server error")
			}
		}()
		return next(ctx, req)
	}
}
