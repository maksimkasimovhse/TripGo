package positions

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

//go:generate go tool mockgen -source=$GOFILE -destination=mocks_test.go -package=positions_test

type tripSource interface {
	StaleTrips(context.Context, time.Duration) ([]trip.StaleTrip, error)
	StaleTripsPage(context.Context, time.Duration, *trip.StaleTrip, int) ([]trip.StaleTrip, error)
	IsStale(context.Context, uuid.UUID, time.Duration) (bool, error)
}

type pushGateway interface {
	RequestPosition(context.Context, uuid.UUID, uuid.UUID) error
}

type ticker interface {
	Ticks() <-chan time.Time
	Stop()
}

type clockTicker struct{ *time.Ticker }

func NewTicker(interval time.Duration) ticker { return clockTicker{time.NewTicker(interval)} }

func (t clockTicker) Ticks() <-chan time.Time { return t.C }
