package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

type writerFunc func(context.Context, ...kafkago.Message) error

func (f writerFunc) WriteMessages(ctx context.Context, messages ...kafkago.Message) error {
	return f(ctx, messages...)
}

func TestPublishTripCompleted(t *testing.T) {
	brokerErr := errors.New("broker unavailable")
	for _, tt := range []struct {
		result string
		err    error
	}{
		{result: "ok"},
		{result: "error", err: brokerErr},
	} {
		t.Run(tt.result, func(t *testing.T) {
			finished := time.Date(2026, 8, 24, 15, 18, 0, 0, time.FixedZone("MSK", 3*60*60))
			ride := trip.Trip{
				ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
				Price: 1450, StartedAt: finished.Add(-18 * time.Minute), FinishedAt: &finished,
			}
			var messages []kafkago.Message
			writer := writerFunc(func(_ context.Context, records ...kafkago.Message) error {
				messages = append(messages, records...)
				return tt.err
			})
			reader := sdkmetric.NewManualReader()
			provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			t.Cleanup(func() {
				if err := provider.Shutdown(context.Background()); err != nil {
					t.Error(err)
				}
			})
			publisher, err := NewTripCompletedPublisher(writer, "trip.events.v1", provider.Meter("test"))
			if err != nil {
				t.Fatal(err)
			}
			if err := publisher.PublishTripCompleted(t.Context(), ride); !errors.Is(err, tt.err) {
				t.Fatalf("publish error = %v, want %v", err, tt.err)
			}
			if len(messages) != 1 {
				t.Fatalf("wrote %d messages, want 1", len(messages))
			}
			message := messages[0]
			headers := make(map[string]string)
			for _, header := range message.Headers {
				headers[header.Key] = string(header.Value)
			}
			var event tripCompletedEvent
			if err := json.Unmarshal(message.Value, &event); err != nil {
				t.Fatal(err)
			}
			if string(message.Key) != ride.ID.String() || headers["event_type"] != "trip.completed" ||
				headers["content-type"] != "application/json" || event.EventID == uuid.Nil ||
				headers["event_id"] != event.EventID.String() {
				t.Errorf("invalid Kafka key or headers: %q, %v", message.Key, headers)
			}
			if event.EventType != "trip.completed" || event.TripID != ride.ID ||
				event.UserID != ride.UserID || event.DriverID != ride.DriverID || event.Price != ride.Price ||
				event.StartedAt.Format(time.RFC3339) != "2026-08-24T12:00:00Z" ||
				event.FinishedAt.Format(time.RFC3339) != "2026-08-24T12:18:00Z" ||
				event.OccurredAt.IsZero() || event.OccurredAt.Location() != time.UTC {
				t.Errorf("unexpected event: %+v", event)
			}
			var data metricdata.ResourceMetrics
			if err := reader.Collect(t.Context(), &data); err != nil {
				t.Fatal(err)
			}
			want := attribute.NewSet(attribute.String("event_type", "trip.completed"), attribute.String("result", tt.result))
			for _, scope := range data.ScopeMetrics {
				for _, instrument := range scope.Metrics {
					if instrument.Name != "tripgo.events.published" {
						continue
					}
					points := instrument.Data.(metricdata.Sum[int64]).DataPoints
					if len(points) != 1 || points[0].Value != 1 || !points[0].Attributes.Equals(&want) {
						t.Fatalf("unexpected publication metrics: %+v", points)
					}
					return
				}
			}
			t.Fatal("publication counter is missing")
		})
	}
}
