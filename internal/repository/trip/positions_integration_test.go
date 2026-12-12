//go:build integration

package repository_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/infra/postgres/transaction"
	"github.com/maksimkasimovhse/TripGo/internal/repository/trip"
	"github.com/maksimkasimovhse/TripGo/internal/usecase/trip/positions"
)

func TestStaleTripsPageWithEqualTimestamps(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	repo := repository.NewTripRepository(pool, time.Second)
	at := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)
	want := make([]uuid.UUID, 0, 3)

	for range 3 {
		ride := integrationTrip()
		ride.StartedAt = at
		cleanupTrips(t, pool, ride.ID)
		if err := repo.Create(ctx, ride); err != nil {
			t.Fatal(err)
		}
		want = append(want, ride.ID)
	}
	slices.SortFunc(want, func(a, b uuid.UUID) int {
		return slices.Compare(a[:], b[:])
	})
	cursor := trip.StaleTrip{LastActivity: at}
	first, err := repo.StaleTripsPage(ctx, time.Hour, &cursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].ID != want[0] || first[1].ID != want[1] {
		t.Fatalf("first page = %+v, want %v", first, want[:2])
	}
	second, err := repo.StaleTripsPage(ctx, time.Hour, &first[1], 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].ID != want[2] {
		t.Fatalf("second page = %+v, want %v", second, want[2:])
	}
}

type cancelStub struct{}

func (cancelStub) Cancel(context.Context, uuid.UUID) {}

func TestPositionsTransaction(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	repo := repository.NewTripRepository(pool, time.Second)
	tx := transaction.New(pool, pgx.ReadCommitted, time.Second)
	uc := positions.New(repo, tx, cancelStub{}, noop.Int64Counter{}, time.Now)
	ride := integrationTrip()
	cleanupTrips(t, pool, ride.ID)
	if err := repo.Create(ctx, ride); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, at := range []time.Time{now, now.Add(-time.Minute), now} {
		if _, err := uc.Save(ctx, trip.Position{TripID: ride.ID, RecordedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	err := tx.Do(ctx, func(ctx context.Context) error {
		later := now.Add(time.Second)
		if err := repo.TouchPosition(ctx, ride.ID, later); err != nil {
			return err
		}
		_, err := repo.InsertPosition(ctx, trip.Position{TripID: ride.ID, Latitude: 91, RecordedAt: later})
		return err
	})
	if err == nil {
		t.Fatal("invalid insert should roll back update")
	}
	stored, err := repo.GetByID(ctx, ride.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.LastPositionAt == nil || !stored.LastPositionAt.Equal(now) {
		t.Fatalf("last position = %v, want %s", stored.LastPositionAt, now)
	}
	route, err := uc.List(ctx, ride.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(route) != 3 || !route[0].RecordedAt.Before(now) || route[1].ID >= route[2].ID {
		t.Fatalf("unexpected route: %+v", route)
	}
	filtered, err := uc.ListFiltered(ctx, ride.ID, trip.PositionFilter{From: &now, To: &now, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].ID != route[1].ID {
		t.Fatalf("filtered route = %+v, want only point %d", filtered, route[1].ID)
	}
	after := now.Add(time.Nanosecond)
	filtered, err = uc.ListFiltered(ctx, ride.ID, trip.PositionFilter{From: &after})
	if err != nil || len(filtered) != 0 {
		t.Fatalf("filtered route = %+v, error = %v, want empty route", filtered, err)
	}
	if _, err := uc.List(ctx, uuid.New()); !errors.Is(err, trip.ErrTripNotFound) {
		t.Fatalf("missing route: %v", err)
	}
}

func TestStaleTrips(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	repo := repository.NewTripRepository(pool, time.Second)
	old, fresh, finished := integrationTrip(), integrationTrip(), integrationTrip()
	cleanupTrips(t, pool, old.ID, fresh.ID, finished.ID)
	for _, ride := range []trip.Trip{old, fresh, finished} {
		if err := repo.Create(ctx, ride); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.TouchPosition(ctx, fresh.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Finish(ctx, finished.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	stale, err := repo.StaleTrips(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uuid.UUID]bool{}
	for _, ride := range stale {
		ids[ride.ID] = true
	}
	if !ids[old.ID] || ids[fresh.ID] || ids[finished.ID] {
		t.Fatalf("incorrect stale trips for scenario: old=%t fresh=%t finished=%t", ids[old.ID], ids[fresh.ID], ids[finished.ID])
	}
}
