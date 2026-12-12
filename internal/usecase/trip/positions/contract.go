package positions

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

//go:generate go tool mockgen -source=$GOFILE -destination=mocks_test.go -package=positions_test

type repository interface {
	TouchPosition(context.Context, uuid.UUID, time.Time) error
	InsertPosition(context.Context, trip.Position) (trip.Position, error)
	ListPositions(context.Context, uuid.UUID, trip.PositionFilter) ([]trip.Position, error)
}

type txManager interface {
	Do(context.Context, func(context.Context) error) error
}

type pendingRequests interface {
	Cancel(context.Context, uuid.UUID)
}
