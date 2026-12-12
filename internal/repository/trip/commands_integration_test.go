//go:build integration

package repository_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/maksimkasimovhse/TripGo/internal/consumer/tripcommands"
	"github.com/maksimkasimovhse/TripGo/internal/infra/kafka"
	"github.com/maksimkasimovhse/TripGo/internal/infra/postgres/transaction"
	repository "github.com/maksimkasimovhse/TripGo/internal/repository/trip"
	"github.com/maksimkasimovhse/TripGo/internal/usecase/trip/create"
)

func TestTripCommandsKafkaIntegration(t *testing.T) {
	brokerEnv := os.Getenv("BROKER_BROKERS")
	if brokerEnv == "" {
		env, err := godotenv.Read(filepath.Join("..", "..", "..", ".env"))
		if err == nil {
			brokerEnv = env["BROKER_BROKERS"]
		}
	}
	if brokerEnv == "" {
		t.Skip("BROKER_BROKERS is needed for Kafka integration")
	}
	brokers := strings.Split(brokerEnv, ",")
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()

	group := "tripgo-test-" + uuid.NewString()
	topic, dlqTopic := group+".commands", group+".dlq"
	client := &kafkago.Client{Addr: kafkago.TCP(brokers...)}
	createCommandTopics(t, ctx, client, topic, dlqTopic)

	user, firstDriver, secondDriver := uuid.New(), uuid.New(), uuid.New()
	firstCommand, secondCommand, busyCommand := uuid.New(), uuid.New(), uuid.New()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE user_id=$1", user); err != nil {
			t.Error(err)
		}
	})
	broker := kafka.NewBroker(brokers, "")
	t.Cleanup(broker.Close)
	writer := broker.NewWriter(topic)
	dlq := broker.NewWriter(dlqTopic)
	t.Cleanup(func() {
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
		if err := dlq.Close(); err != nil {
			t.Error(err)
		}
	})
	logger := slog.New(slog.DiscardHandler)
	trips := repository.NewTripRepository(pool, 3*time.Second)
	history := repository.NewStatusHistoryRepository(pool, 3*time.Second)
	txm := transaction.New(pool, pgx.ReadCommitted, 3*time.Second)
	creator := create.New(logger, txm, trips, history, noop.Int64Counter{}, trips)
	handler, err := tripcommands.New(&creator, dlq, logger, noop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := broker.StartConsumer(group, topic, handler.Handle, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := consumer.Stop(shutdown); err != nil {
			t.Error(err)
		}
	})

	first := tripCommandMessage(t, firstCommand, user, firstDriver)
	invalid := kafkago.Message{Key: first.Key, Value: []byte("{broken")}
	busy := tripCommandMessage(t, busyCommand, user, firstDriver)
	second := tripCommandMessage(t, secondCommand, user, secondDriver)
	if err := writer.WriteMessages(ctx, first, first, invalid, busy, second); err != nil {
		t.Fatalf("write trip commands: %v", err)
	}

	waitForCommandOffset(t, ctx, client, group, topic, 5)
	assertCommandLag(t, broker, group, topic, logger)
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE user_id=$1", user).Scan(&count); err != nil || count != 2 {
		t.Fatalf("found %d trips, want 2: %v", count, err)
	}
	for id, driver := range map[uuid.UUID]uuid.UUID{firstCommand: firstDriver, secondCommand: secondDriver} {
		var got uuid.UUID
		err := pool.QueryRow(ctx, "SELECT t.driver_id FROM processed_commands p JOIN trips t ON t.id=p.trip_id WHERE p.command_id=$1", id).Scan(&got)
		if err != nil || got != driver {
			t.Fatalf("command %s has driver %s, want %s: %v", id, got, driver, err)
		}
	}
	reader := kafkago.NewReader(kafkago.ReaderConfig{Brokers: brokers, Topic: dlqTopic})
	t.Cleanup(func() {
		if err := reader.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, tt := range []struct {
		message kafkago.Message
		reason  string
		offset  string
	}{
		{message: invalid, reason: "invalid_command", offset: "2"},
		{message: busy, reason: "driver_busy", offset: "3"},
	} {
		dead, err := reader.FetchMessage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		headers := make(map[string]string)
		for _, h := range dead.Headers {
			headers[h.Key] = string(h.Value)
		}
		if string(dead.Value) != string(tt.message.Value) || headers["dlq.reason"] != tt.reason ||
			headers["dlq.original_topic"] != topic || headers["dlq.original_partition"] != "0" ||
			headers["dlq.original_offset"] != tt.offset || headers["dlq.error"] == "" || headers["dlq.occurred_at"] == "" {
			t.Fatalf("unexpected DLQ message: %s (%v)", dead.Value, headers)
		}
	}
}

func createCommandTopics(t *testing.T, ctx context.Context, client *kafkago.Client, topics ...string) {
	t.Helper()
	configs := make([]kafkago.TopicConfig, 0, len(topics))
	for _, topic := range topics {
		configs = append(configs, kafkago.TopicConfig{Topic: topic, NumPartitions: 1, ReplicationFactor: 1})
	}
	response, err := client.CreateTopics(ctx, &kafkago.CreateTopicsRequest{Topics: configs})
	if err != nil {
		t.Fatal(err)
	}
	var created []string
	for _, topic := range topics {
		if response.Errors[topic] == nil {
			created = append(created, topic)
		}
	}
	t.Cleanup(func() {
		if len(created) == 0 {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		response, err := client.DeleteTopics(cleanup, &kafkago.DeleteTopicsRequest{Topics: created})
		if err != nil {
			t.Error(err)
			return
		}
		for topic, err := range response.Errors {
			if err != nil {
				t.Errorf("delete test topic %s: %v", topic, err)
			}
		}
	})
	for topic, err := range response.Errors {
		if err != nil {
			t.Fatalf("create test topic %s: %v", topic, err)
		}
	}
}

func tripCommandMessage(t *testing.T, id, user, driver uuid.UUID) kafkago.Message {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"command_id": id, "user_id": user, "driver_id": driver,
		"start_point": map[string]float64{"latitude": 59.9, "longitude": 30.3},
		"end_point":   map[string]float64{"latitude": 60, "longitude": 30.4},
		"price":       500, "issued_at": time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return kafkago.Message{Key: []byte(driver.String()), Value: body}
}

func waitForCommandOffset(t *testing.T, ctx context.Context, client *kafkago.Client, group, topic string, want int64) {
	t.Helper()
	ticks := time.NewTicker(100 * time.Millisecond)
	defer ticks.Stop()
	for {
		response, err := client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: {0}}})
		if err == nil && response.Error == nil {
			for _, partition := range response.Topics[topic] {
				if partition.Error == nil && partition.CommittedOffset == want {
					return
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("did not commit offset %d: %v", want, ctx.Err())
		case <-ticks.C:
		}
	}
}

func assertCommandLag(t *testing.T, broker *kafka.Broker, group, topic string, logger *slog.Logger) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	if err := broker.ObserveConsumerLag(group, topic, provider.Meter("test"), logger); err != nil {
		t.Fatal(err)
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	for _, scope := range data.ScopeMetrics {
		for _, instrument := range scope.Metrics {
			if instrument.Name != "tripgo.consumer.lag" {
				continue
			}
			points := instrument.Data.(metricdata.Gauge[int64]).DataPoints
			if len(points) != 1 || points[0].Value != 0 {
				t.Fatalf("expected zero command lag, got %v", points)
			}
			return
		}
	}
	t.Fatal("command lag metric is missing")
}
