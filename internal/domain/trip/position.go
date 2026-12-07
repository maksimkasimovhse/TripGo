package trip

import (
	"time"

	"github.com/google/uuid"
)

type Position struct {
	ID         int64
	TripID     uuid.UUID
	Latitude   float64
	Longitude  float64
	RecordedAt time.Time
}

type PositionFilter struct {
	From  *time.Time
	To    *time.Time
	Limit int32
}

func (p Position) Validate(now time.Time) error {
	if !validCoordinates(p.Latitude, p.Longitude) {
		return &ValidationError{Field: "coordinates", Message: "are out of range"}
	}
	if p.RecordedAt.IsZero() || p.RecordedAt.After(now.Add(time.Minute)) {
		return &ValidationError{Field: "recorded_at", Message: "must be set and at most one minute in the future"}
	}
	return nil
}

type StaleTrip struct {
	ID           uuid.UUID
	DriverID     uuid.UUID
	LastActivity time.Time
}
