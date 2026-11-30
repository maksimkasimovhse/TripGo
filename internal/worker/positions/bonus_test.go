package positions

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

type pageSource struct {
	sourceStub
	rows  []trip.StaleTrip
	calls int
}

func (s *pageSource) StaleTripsPage(_ context.Context, _ time.Duration, after *trip.StaleTrip, limit int) ([]trip.StaleTrip, error) {
	s.calls++
	start := 0
	if after != nil {
		for start < len(s.rows) && s.rows[start].ID != after.ID {
			start++
		}
		start++
	}
	return s.rows[start:min(start+limit, len(s.rows))], nil
}

func TestScannerReadsPagesUntilFull(t *testing.T) {
	rows := make([]trip.StaleTrip, 250)
	now := time.Now()
	for i := range rows {
		rows[i] = trip.StaleTrip{ID: uuid.New(), LastActivity: now}
	}
	for _, tc := range []struct {
		name                    string
		capacity, calls, queued int
	}{
		{"all pages", 250, 3, 250},
		{"full queue", 50, 1, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &pageSource{rows: rows}
			p := testPool(t, Config{QueueSize: tc.capacity, BatchSize: 100}, source, nil)
			p.check(t.Context())
			if source.calls != tc.calls || len(p.pending) != tc.queued {
				t.Fatalf("pages=%d queued=%d, want %d and %d", source.calls, len(p.pending), tc.calls, tc.queued)
			}
		})
	}
}

func TestPriorityQueue(t *testing.T) {
	ctx := t.Context()
	p := testPool(t, Config{QueueSize: 2, Priority: true}, sourceStub{}, nil)
	now := time.Now()
	old := trip.StaleTrip{ID: uuid.New(), LastActivity: now.Add(-2 * time.Minute)}
	middle := trip.StaleTrip{ID: uuid.New(), LastActivity: now.Add(-time.Minute)}
	fresh := trip.StaleTrip{ID: uuid.New(), LastActivity: now}
	p.enqueue(ctx, fresh, trace.SpanContext{})
	p.enqueue(ctx, middle, trace.SpanContext{})
	if got := p.enqueue(ctx, old, trace.SpanContext{}); got != queued {
		t.Fatalf("old trip = %q", got)
	}
	if got := p.enqueue(ctx, fresh, trace.SpanContext{}); got != dropped {
		t.Fatalf("fresh trip = %q", got)
	}
	if got := p.take().trip.ID; got != old.ID {
		t.Fatalf("first = %s, want %s", got, old.ID)
	}
	p.Cancel(ctx, middle.ID)
	if p.queueSize() != 0 || p.pending[middle.ID] != nil || p.pending[fresh.ID] != nil {
		t.Fatal("canceled or evicted trip left in queue")
	}
}
