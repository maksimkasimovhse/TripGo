package positions

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type manualTicker chan time.Time

func (t manualTicker) Ticks() <-chan time.Time { return t }
func (manualTicker) Stop()                     {}

type sourceStub struct {
	scans chan struct{}
	trips []trip.StaleTrip
}

func (s sourceStub) StaleTrips(ctx context.Context, _ time.Duration) ([]trip.StaleTrip, error) {
	if s.scans != nil {
		select {
		case s.scans <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.trips, nil
}

func (s sourceStub) StaleTripsPage(ctx context.Context, age time.Duration, _ *trip.StaleTrip, _ int) ([]trip.StaleTrip, error) {
	return s.StaleTrips(ctx, age)
}

func (sourceStub) IsStale(context.Context, uuid.UUID, time.Duration) (bool, error) { return true, nil }

type pushFunc func(context.Context, uuid.UUID, uuid.UUID) error

func (p pushFunc) RequestPosition(ctx context.Context, driver, trip uuid.UUID) error {
	return p(ctx, driver, trip)
}

func testPool(t *testing.T, cfg Config, source tripSource, push pushGateway) *Pool {
	t.Helper()
	metrics, err := NewMetrics(noop.NewMeterProvider().Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, source, push, slog.New(slog.DiscardHandler), tracenoop.NewTracerProvider().Tracer("test"), metrics)
}

func TestQueueDedupOverflowAndCancel(t *testing.T) {
	ctx := t.Context()
	calls := 0
	pool := testPool(t, Config{Workers: 1, QueueSize: 1, Timeout: time.Second}, sourceStub{}, pushFunc(func(context.Context, uuid.UUID, uuid.UUID) error {
		calls++
		return nil
	}))
	a, b := trip.StaleTrip{ID: uuid.New()}, trip.StaleTrip{ID: uuid.New()}
	for _, tc := range []struct {
		trip trip.StaleTrip
		want string
	}{{a, queued}, {a, duplicate}, {b, dropped}} {
		if got := pool.enqueue(ctx, tc.trip, tracenoop.Span{}.SpanContext()); got != tc.want {
			t.Errorf("enqueue = %s, want %s", got, tc.want)
		}
	}
	pool.Cancel(ctx, a.ID)
	pool.handle(ctx, <-pool.queue)
	if calls != 0 || len(pool.pending) != 0 {
		t.Fatalf("canceled job called push or remained pending")
	}
}

func TestWorkersDrainAfterScannerStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	scans := make(chan struct{}, 2)
	ticks := make(manualTicker, 1)
	trips := make([]trip.StaleTrip, 4)
	for i := range trips {
		trips[i].ID = uuid.New()
	}
	entered := make(chan uuid.UUID, 4)
	release := make(chan struct{})
	pool := testPool(t, Config{Workers: 2, QueueSize: 4, Timeout: 5 * time.Second}, sourceStub{scans: scans, trips: trips},
		pushFunc(func(ctx context.Context, _, id uuid.UUID) error {
			entered <- id
			select {
			case <-release:
				return errors.New("push unavailable")
			case <-ctx.Done():
				return ctx.Err()
			}
		}))
	pool.Start(ctx, ticks)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := pool.Stop(cleanup); err != nil {
			t.Error(err)
		}
	})
	ticks <- time.Now()
	seen := map[uuid.UUID]bool{}
	for range 2 {
		select {
		case id := <-entered:
			seen[id] = true
		case <-ctx.Done():
			t.Fatal("workers did not start")
		}
	}
	select {
	case <-entered:
		t.Fatal("more work than configured workers")
	default:
	}
	cancel()
	close(release)
	shutdownCtx, stopShutdown := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer stopShutdown()
	if err := pool.Stop(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	for len(entered) > 0 {
		seen[<-entered] = true
	}
	if len(seen) != len(trips) {
		t.Fatalf("processed %d of %d trips", len(seen), len(trips))
	}
}
