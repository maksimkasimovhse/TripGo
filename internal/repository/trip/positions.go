package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/infra/postgres/transaction"
)

func (r *TripRepository) TouchPosition(ctx context.Context, id uuid.UUID, recordedAt time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	db := transaction.GetExecutor(ctx, r.pool)
	tag, err := db.Exec(ctx, `UPDATE trips SET last_position_at = GREATEST(last_position_at, $2)
 WHERE id = $1 AND status = 'active'`, id, recordedAt)
	if err != nil {
		return fmt.Errorf("update last position: %w", err)
	}
	if tag.RowsAffected() != 0 {
		return nil
	}
	var exists bool
	if err := db.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM trips WHERE id = $1)", id).Scan(&exists); err != nil {
		return fmt.Errorf("check trip: %w", err)
	}
	if !exists {
		return trip.ErrTripNotFound
	}
	return trip.ErrTripCompleted
}

func (r *TripRepository) InsertPosition(ctx context.Context, p trip.Position) (trip.Position, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	err := transaction.GetExecutor(ctx, r.pool).QueryRow(ctx, `INSERT INTO trip_positions
 (trip_id, latitude, longitude, recorded_at) VALUES ($1,$2,$3,$4)
 RETURNING id, recorded_at`, p.TripID, p.Latitude, p.Longitude, p.RecordedAt).Scan(&p.ID, &p.RecordedAt)
	if err != nil {
		return trip.Position{}, fmt.Errorf("insert position: %w", err)
	}
	p.RecordedAt = p.RecordedAt.UTC()
	return p, nil
}

func (r *TripRepository) ListPositions(ctx context.Context, id uuid.UUID, filter trip.PositionFilter) ([]trip.Position, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	from := filter.From
	if from != nil && from.Nanosecond()%int(time.Microsecond) != 0 {
		// Lower bounds round up to the precision of PostgreSQL timestamps.
		at := from.Truncate(time.Microsecond).Add(time.Microsecond)
		from = &at
	}

	rows, err := r.pool.Query(ctx, `SELECT p.id, p.latitude, p.longitude, p.recorded_at
 FROM trips t
 LEFT JOIN LATERAL (
   SELECT id, latitude, longitude, recorded_at
   FROM trip_positions
   WHERE trip_id = t.id
     AND ($2::timestamptz IS NULL OR recorded_at >= $2)
     AND ($3::timestamptz IS NULL OR recorded_at <= $3)
   ORDER BY recorded_at, id
   LIMIT NULLIF($4::integer, 0)
 ) p ON true
 WHERE t.id = $1
 ORDER BY p.recorded_at, p.id`, id, from, filter.To, filter.Limit)
	if err != nil {
		return nil, fmt.Errorf("list positions: %w", err)
	}
	positions, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*trip.Position, error) {
		var pointID *int64
		var lat, lon *float64
		var recorded *time.Time
		if err := row.Scan(&pointID, &lat, &lon, &recorded); err != nil {
			return nil, err
		}
		if pointID == nil {
			return nil, nil
		}
		return &trip.Position{ID: *pointID, TripID: id, Latitude: *lat, Longitude: *lon, RecordedAt: recorded.UTC()}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("read positions: %w", err)
	}
	if len(positions) == 0 {
		return nil, trip.ErrTripNotFound
	}
	result := make([]trip.Position, 0, len(positions))
	for _, p := range positions {
		if p != nil {
			result = append(result, *p)
		}
	}
	return result, nil
}

const staleTripsSQL = `SELECT id, driver_id, COALESCE(last_position_at, started_at)
 FROM trips WHERE status = 'active'
 AND COALESCE(last_position_at, started_at) < now() - $1::bigint * interval '1 microsecond'`

const staleOrder = ` ORDER BY COALESCE(last_position_at, started_at), id`

func (r *TripRepository) StaleTrips(ctx context.Context, age time.Duration) ([]trip.StaleTrip, error) {
	return r.findStaleTrips(ctx, staleTripsSQL+staleOrder, age.Microseconds())
}

func (r *TripRepository) StaleTripsPage(ctx context.Context, age time.Duration, after *trip.StaleTrip, limit int) ([]trip.StaleTrip, error) {
	if after == nil {
		return r.findStaleTrips(ctx, staleTripsSQL+staleOrder+" LIMIT $2", age.Microseconds(), limit)
	}
	return r.findStaleTrips(ctx, staleTripsSQL+` AND (COALESCE(last_position_at, started_at),id) > ($2,$3)`+
		staleOrder+" LIMIT $4", age.Microseconds(), after.LastActivity, after.ID, limit)
}

func (r *TripRepository) findStaleTrips(ctx context.Context, query string, args ...any) ([]trip.StaleTrip, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("find stale trips: %w", err)
	}
	trips, err := pgx.CollectRows(rows, pgx.RowToStructByPos[trip.StaleTrip])
	if err != nil {
		return nil, fmt.Errorf("read stale trips: %w", err)
	}
	return trips, nil
}

func (r *TripRepository) IsStale(ctx context.Context, id uuid.UUID, age time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	var stale bool
	err := r.pool.QueryRow(ctx, `SELECT status = 'active' AND COALESCE(last_position_at,started_at)
 < now() - $2::bigint * interval '1 microsecond' FROM trips WHERE id=$1`, id, age.Microseconds()).Scan(&stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("recheck stale trip: %w", err)
	}
	return stale, nil
}
