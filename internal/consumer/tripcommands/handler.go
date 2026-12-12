package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/usecase/trip/create"
)

type tripCreator interface {
	CreateFromCommand(context.Context, uuid.UUID, create.Input) (bool, error)
}

type dlqWriter interface {
	WriteMessages(context.Context, ...kafkago.Message) error
}

type Handler struct {
	creator tripCreator
	dlq     dlqWriter
	logger  *slog.Logger
	count   metric.Int64Counter
}

func New(creator tripCreator, dlq dlqWriter, logger *slog.Logger, meter metric.Meter) (*Handler, error) {
	count, err := meter.Int64Counter("tripgo.commands.consumed", metric.WithUnit("{command}"))
	if err != nil {
		return nil, fmt.Errorf("create commands consumed counter: %w", err)
	}
	return &Handler{creator: creator, dlq: dlq, logger: logger, count: count}, nil
}

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type createTripCommand struct {
	ID       uuid.UUID  `json:"command_id"`
	UserID   uuid.UUID  `json:"user_id"`
	DriverID uuid.UUID  `json:"driver_id"`
	Start    point      `json:"start_point"`
	End      point      `json:"end_point"`
	Price    *int64     `json:"price"`
	IssuedAt *time.Time `json:"issued_at"`
}

func decode(message kafkago.Message) (uuid.UUID, create.Input, error) {
	var cmd createTripCommand
	if err := json.Unmarshal(message.Value, &cmd); err != nil {
		return uuid.Nil, create.Input{}, fmt.Errorf("decode trip command: %w", err)
	}
	if cmd.ID == uuid.Nil || cmd.UserID == uuid.Nil || cmd.DriverID == uuid.Nil ||
		cmd.Start.Latitude == nil || cmd.Start.Longitude == nil ||
		cmd.End.Latitude == nil || cmd.End.Longitude == nil || cmd.Price == nil ||
		cmd.IssuedAt == nil || cmd.IssuedAt.IsZero() {
		return uuid.Nil, create.Input{}, errors.New("missing required fields in trip command")
	}
	if string(message.Key) != cmd.DriverID.String() {
		return uuid.Nil, create.Input{}, errors.New("message key must match driver_id")
	}
	return cmd.ID, create.Input{
		ID: uuid.New(), UserID: cmd.UserID, DriverID: cmd.DriverID, Price: *cmd.Price,
		StartLatitude: *cmd.Start.Latitude, StartLongitude: *cmd.Start.Longitude,
		EndLatitude: *cmd.End.Latitude, EndLongitude: *cmd.End.Longitude,
	}, nil
}

func (h *Handler) Handle(ctx context.Context, message kafkago.Message) error {
	commandID, input, err := decode(message)
	if err != nil {
		return h.sendToDLQ(ctx, message, "invalid_command", err)
	}
	processCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	created, err := h.creator.CreateFromCommand(processCtx, commandID, input)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var invalid *trip.ValidationError
		reason := "processing_error"
		if errors.As(err, &invalid) {
			reason = "invalid_command"
		} else if errors.Is(err, trip.ErrDriverBusy) {
			reason = "driver_busy"
		}
		return h.sendToDLQ(ctx, message, reason, err)
	}
	result := "duplicate"
	if created {
		result = "ok"
	}
	h.record(ctx, result)
	return nil
}

func (h *Handler) sendToDLQ(ctx context.Context, message kafkago.Message, reason string, cause error) error {
	headers := append(slices.Clone(message.Headers),
		kafkago.Header{Key: "dlq.reason", Value: []byte(reason)},
		kafkago.Header{Key: "dlq.error", Value: []byte(cause.Error())},
		kafkago.Header{Key: "dlq.original_topic", Value: []byte(message.Topic)},
		kafkago.Header{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(message.Partition))},
		kafkago.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(message.Offset, 10))},
		kafkago.Header{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
	)
	writeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := h.dlq.WriteMessages(writeCtx, kafkago.Message{Key: message.Key, Value: message.Value, Headers: headers}); err != nil {
		return fmt.Errorf("write trip command to DLQ (%s): %w", reason, err)
	}
	h.logger.ErrorContext(ctx, "trip command sent to DLQ", "reason", reason, "error", cause,
		"topic", message.Topic, "partition", message.Partition, "offset", message.Offset)
	h.record(ctx, "dlq")
	return nil
}

func (h *Handler) record(ctx context.Context, result string) {
	h.count.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}
