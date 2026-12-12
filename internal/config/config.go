package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	LogLevel              string
	PositionCheckInterval time.Duration
	PositionScanBatchSize int
	PositionPriority      bool
	PositionStaleAfter    time.Duration
	PositionWorkers       int
	PositionQueueSize     int
	PushGRPCAddr          string
	PushRequestTimeout    time.Duration
	BrokerBrokers         []string
	BrokerAdvertisedAddr  string
	TripEventsTopic       string
	TripCommandsTopic     string
	TripCommandsDLQTopic  string
	ConsumerGroup         string

	HTTPAddr          string
	GRPCAddr          string
	ShutdownTimeout   time.Duration
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration

	DatabaseURL     string
	MaxConns        int32
	MinConns        int32
	MaxConnLifetime time.Duration
	ConnectTimeout  time.Duration
	QueryTimeout    time.Duration
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	var errs []error
	priority, err := strconv.ParseBool(getString("POSITION_PRIORITY_QUEUE", "false"))
	if err != nil {
		errs = append(errs, fmt.Errorf("POSITION_PRIORITY_QUEUE: %w", err))
	}

	cfg := Config{
		PositionPriority:      priority,
		PositionScanBatchSize: int(getInt32("POSITION_SCAN_BATCH_SIZE", 100, &errs)),
		PositionCheckInterval: getDuration("POSITION_CHECK_INTERVAL", 30*time.Second, &errs),
		PositionStaleAfter:    getDuration("POSITION_STALE_AFTER", 60*time.Second, &errs),
		PositionWorkers:       int(getInt32("POSITION_WORKERS", 4, &errs)),
		PositionQueueSize:     int(getInt32("POSITION_QUEUE_SIZE", 100, &errs)),
		PushGRPCAddr:          os.Getenv("PUSH_GRPC_ADDR"),
		PushRequestTimeout:    getDuration("PUSH_REQUEST_TIMEOUT", time.Second, &errs),
		BrokerAdvertisedAddr:  strings.TrimSpace(os.Getenv("BROKER_ADVERTISED_ADDR")),
		TripEventsTopic:       getString("TRIP_EVENTS_TOPIC", "trip.events.v1"),
		TripCommandsTopic:     getString("TRIP_COMMANDS_TOPIC", "trip.commands.v1"),
		TripCommandsDLQTopic:  getString("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq"),
		ConsumerGroup:         getString("CONSUMER_GROUP", "trip-service"),
		HTTPAddr:              getString("HTTP_ADDR", ":8080"),
		GRPCAddr:              getString("GRPC_ADDR", ":9091"),
		ShutdownTimeout:       getDuration("SHUTDOWN_TIMEOUT", 5*time.Second, &errs),
		ReadHeaderTimeout:     getDuration("HTTP_READ_HEADER_TIMEOUT", 2*time.Second, &errs),
		ReadTimeout:           getDuration("HTTP_READ_TIMEOUT", 10*time.Second, &errs),
		WriteTimeout:          getDuration("HTTP_WRITE_TIMEOUT", 10*time.Second, &errs),
		IdleTimeout:           getDuration("HTTP_IDLE_TIMEOUT", 3*time.Minute, &errs),

		DatabaseURL:     os.Getenv("DATABASE_URL"),
		MaxConns:        getInt32("DATABASE_MAX_CONNS", 10, &errs),
		MinConns:        getInt32("DATABASE_MIN_CONNS", 2, &errs),
		MaxConnLifetime: getDuration("DATABASE_MAX_CONN_LIFETIME", 30*time.Minute, &errs),
		ConnectTimeout:  getDuration("DATABASE_CONNECT_TIMEOUT", 5*time.Second, &errs),
		QueryTimeout:    getDuration("DATABASE_QUERY_TIMEOUT", 3*time.Second, &errs),
	}
	for _, broker := range strings.Split(os.Getenv("BROKER_BROKERS"), ",") {
		if broker = strings.TrimSpace(broker); broker != "" {
			cfg.BrokerBrokers = append(cfg.BrokerBrokers, broker)
		}
	}

	if cfg.BrokerAdvertisedAddr != "" && len(cfg.BrokerBrokers) != 1 {
		errs = append(errs, errors.New("BROKER_ADVERTISED_ADDR requires exactly one address in BROKER_BROKERS"))
	}

	cfg.LogLevel = getString("LOG_LEVEL", "info")
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL: must be debug, info, warn or error, got %q", cfg.LogLevel))
	}

	if cfg.PositionScanBatchSize < 0 {
		errs = append(errs, errors.New("POSITION_SCAN_BATCH_SIZE must be nonnegative"))
	}
	if cfg.PositionWorkers <= 0 || cfg.PositionQueueSize <= 0 {
		errs = append(errs, errors.New("POSITION_WORKERS and POSITION_QUEUE_SIZE must be positive"))
	}
	if cfg.PushGRPCAddr == "" {
		errs = append(errs, errors.New("PUSH_GRPC_ADDR is required"))
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if cfg.MaxConns <= 0 {
		errs = append(errs, errors.New("DATABASE_MAX_CONNS must be positive"))
	}
	if cfg.MinConns < 0 || cfg.MinConns > cfg.MaxConns {
		errs = append(errs, fmt.Errorf("DATABASE_MIN_CONNS must be between 0 and DATABASE_MAX_CONNS (%d)", cfg.MaxConns))
	}
	if cfg.QueryTimeout >= cfg.WriteTimeout {
		errs = append(errs, errors.New("DATABASE_QUERY_TIMEOUT must be less than HTTP_WRITE_TIMEOUT"))
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

func getString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getDuration(key string, def time.Duration, errs *[]error) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: invalid duration %q", key, v))
		return def
	}
	if d <= 0 {
		*errs = append(*errs, fmt.Errorf("%s: must be positive, got %s", key, d))
		return def
	}
	return d
}

func getInt32(key string, def int32, errs *[]error) int32 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s: invalid integer %q", key, v))
		return def
	}
	return int32(n)
}
