package positions

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

type Usecase struct {
	repo    repository
	tx      txManager
	pending pendingRequests
	saved   metric.Int64Counter
	now     func() time.Time
}

func New(repo repository, tx txManager, pending pendingRequests, saved metric.Int64Counter, now func() time.Time) *Usecase {
	return &Usecase{repo: repo, tx: tx, pending: pending, saved: saved, now: now}
}

func (u *Usecase) Save(ctx context.Context, p trip.Position) (trip.Position, error) {
	if err := p.Validate(u.now()); err != nil {
		return trip.Position{}, err
	}
	var saved trip.Position
	err := u.tx.Do(ctx, func(ctx context.Context) error {
		if err := u.repo.TouchPosition(ctx, p.TripID, p.RecordedAt); err != nil {
			return err
		}
		var err error
		saved, err = u.repo.InsertPosition(ctx, p)
		return err
	})
	if err != nil {
		return trip.Position{}, fmt.Errorf("save trip position: %w", err)
	}
	u.pending.Cancel(ctx, p.TripID)
	u.saved.Add(ctx, 1)
	return saved, nil
}

func (u *Usecase) List(ctx context.Context, id uuid.UUID) ([]trip.Position, error) {
	return u.ListFiltered(ctx, id, trip.PositionFilter{})
}

func (u *Usecase) ListFiltered(ctx context.Context, id uuid.UUID, filter trip.PositionFilter) ([]trip.Position, error) {
	if filter.Limit < 0 {
		return nil, &trip.ValidationError{Field: "limit", Message: "must be non-negative"}
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return nil, &trip.ValidationError{Field: "from", Message: "must be at or before to"}
	}
	return u.repo.ListPositions(ctx, id, filter)
}
