package convert

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
)

func Trip(ride trip.Trip) *tripv1.Trip {
	state := tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch ride.Status {
	case trip.StatusActive:
		state = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &tripv1.Trip{
		Id:             ride.ID.String(),
		UserId:         ride.UserID.String(),
		DriverId:       ride.DriverID.String(),
		StartPoint:     coordinates(ride.StartLatitude, ride.StartLongitude),
		EndPoint:       coordinates(ride.EndLatitude, ride.EndLongitude),
		Price:          ride.Price,
		Status:         state,
		StartedAt:      timestamp(&ride.StartedAt),
		FinishedAt:     timestamp(ride.FinishedAt),
		LastPositionAt: timestamp(ride.LastPositionAt),
	}
}

func Position(point trip.Position) *tripv1.Position {
	return &tripv1.Position{
		Id:          point.ID,
		TripId:      point.TripID.String(),
		Coordinates: coordinates(point.Latitude, point.Longitude),
		RecordedAt:  timestamp(&point.RecordedAt),
	}
}

func coordinates(latitude, longitude float64) *tripv1.Coordinates {
	return &tripv1.Coordinates{Latitude: latitude, Longitude: longitude}
}

func timestamp(at *time.Time) *timestamppb.Timestamp {
	if at == nil || at.IsZero() {
		return nil
	}
	return timestamppb.New(*at)
}
