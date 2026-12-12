package positions_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/mock/gomock"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/usecase/trip/positions"
)

func TestSavePosition(t *testing.T) {
	now := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	commitErr := errors.New("commit failed")
	for _, tc := range []struct {
		name      string
		delta     time.Duration
		latitude  float64
		commitErr error
		invalid   bool
	}{
		{name: "success", delta: time.Minute},
		{name: "commit failed", commitErr: commitErr},
		{name: "future timestamp", delta: time.Minute + time.Second, invalid: true},
		{name: "out of range", latitude: 91, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := NewMockrepository(ctrl)
			tx := NewMocktxManager(ctrl)
			pending := NewMockpendingRequests(ctrl)
			p := trip.Position{TripID: uuid.New(), Latitude: tc.latitude, RecordedAt: now.Add(tc.delta)}
			saved := p
			saved.ID = 1
			ctx := t.Context()
			if !tc.invalid {
				tx.EXPECT().Do(ctx, gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return tc.commitErr
				})
				gomock.InOrder(repo.EXPECT().TouchPosition(ctx, p.TripID, p.RecordedAt), repo.EXPECT().InsertPosition(ctx, p).Return(saved, nil))
				if tc.commitErr == nil {
					pending.EXPECT().Cancel(ctx, p.TripID)
				}
			}
			uc := positions.New(repo, tx, pending, noop.Int64Counter{}, func() time.Time { return now })
			got, err := uc.Save(ctx, p)
			if tc.invalid {
				var validationErr *trip.ValidationError
				if !errors.As(err, &validationErr) {
					t.Fatalf("validation error = %v", err)
				}
				return
			}
			if !errors.Is(err, tc.commitErr) {
				t.Fatalf("Save error=%v, want %v", err, tc.commitErr)
			}
			if err == nil && got != saved {
				t.Fatalf("Save=%+v, want %+v", got, saved)
			}
		})
	}
}

func TestListPositions(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := NewMockrepository(ctrl)
	id := uuid.New()
	repo.EXPECT().ListPositions(t.Context(), id, trip.PositionFilter{}).Return(nil, trip.ErrTripNotFound)
	uc := positions.New(repo, nil, nil, noop.Int64Counter{}, time.Now)
	if _, err := uc.List(t.Context(), id); !errors.Is(err, trip.ErrTripNotFound) {
		t.Fatalf("List error=%v", err)
	}
}
