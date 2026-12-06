package tripgrpc

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	tripv1 "github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type tripGetter interface {
	Get(ctx context.Context, tripID uuid.UUID) (trip.Trip, error)
}

type Handler struct {
	tripv1.UnimplementedTripServiceServer
	getter tripGetter
}

func New(getter tripGetter) Handler {
	return Handler{getter: getter}
}

var _ tripv1.TripServiceServer = (*Handler)(nil)

func (h Handler) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	id, err := uuid.Parse(req.GetTripId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "trip_id must be a UUID")
	}

	ride, err := h.getter.Get(ctx, id)

	if err != nil {
		return nil, toGRPCError(err)
	}

	return toProtoTrip(ride), nil
}

func toProtoTrip(ride trip.Trip) *tripv1.Trip {
	state := tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED

	switch ride.Status {
	case trip.StatusActive:
		state = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}

	return &tripv1.Trip{
		Id:       ride.ID.String(),
		UserId:   ride.UserID.String(),
		DriverId: ride.DriverID.String(),
		StartPoint: &tripv1.Coordinates{
			Latitude:  ride.StartLatitude,
			Longitude: ride.StartLongitude,
		},
		EndPoint: &tripv1.Coordinates{
			Latitude:  ride.EndLatitude,
			Longitude: ride.EndLongitude,
		},
		Price:          ride.Price,
		Status:         state,
		StartedAt:      toTimestamp(&ride.StartedAt),
		FinishedAt:     toTimestamp(ride.FinishedAt),
		LastPositionAt: toTimestamp(ride.LastPositionAt),
	}
}

func toTimestamp(at *time.Time) *timestamppb.Timestamp {
	if at == nil || at.IsZero() {
		return nil
	}
	return timestamppb.New(*at)
}

func toGRPCError(err error) error {
	var validationErr *trip.ValidationError
	switch {
	case errors.As(err, &validationErr):
		return status.Error(codes.InvalidArgument, validationErr.Error())
	case errors.Is(err, trip.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, trip.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip already completed")
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver already has an active trip")
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}
