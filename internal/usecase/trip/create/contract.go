package create

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

//go:generate go tool mockgen -source=$GOFILE -destination=mocks_test.go -package=create_test -mock_names=tripRepo=MockTripRepository,historyRepo=MockHistoryRepository,txManager=MockTxManager,commandInbox=MockCommandInbox

type tripRepo interface {
	Create(ctx context.Context, trip trip.Trip) error
}

type historyRepo interface {
	Add(ctx context.Context, tripID uuid.UUID, from *trip.Status, to trip.Status, changedAt time.Time) error
}

type commandInbox interface {
	TryRecord(ctx context.Context, commandID, tripID uuid.UUID) (bool, error)
}

type txManager interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}
