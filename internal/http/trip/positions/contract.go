package positions

import (
	"context"

	"github.com/google/uuid"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

//go:generate go tool mockgen -source=$GOFILE -destination=mocks_test.go -package=positions_test

type usecase interface {
	Save(context.Context, trip.Position) (trip.Position, error)
	List(context.Context, uuid.UUID) ([]trip.Position, error)
}
