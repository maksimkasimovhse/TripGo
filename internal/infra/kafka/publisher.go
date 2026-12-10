package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

const (
	completedEventType = "trip.completed"
	publishTimeout     = 2 * time.Second
)

type eventWriter interface {
	WriteMessages(ctx context.Context, msgs ...kafkago.Message) error
}

type TripCompletedPublisher struct {
	writer   eventWriter
	topic    string
	duration metric.Float64Histogram
	count    metric.Int64Counter
}

type tripCompletedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

func NewTripCompletedPublisher(writer eventWriter, topic string, meter metric.Meter) (*TripCompletedPublisher, error) {
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create publish duration histogram: %w", err)
	}
	count, err := meter.Int64Counter("tripgo.events.published", metric.WithUnit("{event}"))
	if err != nil {
		return nil, fmt.Errorf("create published events counter: %w", err)
	}
	return &TripCompletedPublisher{writer: writer, topic: topic, duration: duration, count: count}, nil
}

func (p *TripCompletedPublisher) PublishTripCompleted(ctx context.Context, ride trip.Trip) error {
	err := p.publish(ctx, ride)
	result := "ok"
	if err != nil {
		result = "error"
	}
	p.count.Add(ctx, 1, metric.WithAttributes(
		attribute.String("event_type", completedEventType),
		attribute.String("result", result),
	))
	return err
}

func (p *TripCompletedPublisher) publish(ctx context.Context, ride trip.Trip) error {
	if ride.FinishedAt == nil {
		return errors.New("finished_at is missing from completed trip")
	}
	event := tripCompletedEvent{
		EventID: uuid.New(), EventType: completedEventType, TripID: ride.ID,
		UserID: ride.UserID, DriverID: ride.DriverID, Price: ride.Price,
		StartedAt: ride.StartedAt.UTC(), FinishedAt: ride.FinishedAt.UTC(), OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode trip.completed: %w", err)
	}
	publishCtx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	started := time.Now()
	err = p.writer.WriteMessages(publishCtx, kafkago.Message{
		Key:   []byte(ride.ID.String()),
		Value: body,
		Headers: []kafkago.Header{
			{Key: "event_type", Value: []byte(event.EventType)},
			{Key: "event_id", Value: []byte(event.EventID.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	})
	p.duration.Record(ctx, time.Since(started).Seconds(),
		metric.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	if err != nil {
		return fmt.Errorf("write trip.completed: %w", err)
	}
	return nil
}
