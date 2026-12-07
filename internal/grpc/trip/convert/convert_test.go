package convert_test

import (
	"testing"
	"time"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/convert"
)

func TestTripOmitsUnsetTimestamps(t *testing.T) {
	t.Run("nil optional times", func(t *testing.T) {
		got := convert.Trip(trip.Trip{})
		if got.GetStartedAt() != nil || got.GetFinishedAt() != nil || got.GetLastPositionAt() != nil {
			t.Errorf("unset times must be omitted: %v", got)
		}
	})
	t.Run("zero optional times", func(t *testing.T) {
		var zero time.Time
		got := convert.Trip(trip.Trip{FinishedAt: &zero, LastPositionAt: &zero})
		if got.GetFinishedAt() != nil || got.GetLastPositionAt() != nil {
			t.Errorf("zero times must be omitted: %v", got)
		}
	})
}
