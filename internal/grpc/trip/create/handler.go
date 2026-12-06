package create

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/domainerror"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/convert"
	createuc "github.com/maksimkasimovhse/TripGo/internal/usecase/trip/create"
)

type usecase interface {
	Create(context.Context, createuc.Input) (trip.Trip, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) Handler {
	return Handler{uc: uc}
}

func (h Handler) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "user_id must be a UUID")
	}
	driverID, err := uuid.Parse(req.GetDriverId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "driver_id must be a UUID")
	}
	start, end := req.GetStartPoint(), req.GetEndPoint()
	if start == nil || end == nil {
		return nil, status.Error(codes.InvalidArgument, "start_point and end_point are required")
	}

	ride, err := h.uc.Create(ctx, createuc.Input{
		ID:             uuid.New(),
		UserID:         userID,
		DriverID:       driverID,
		StartLatitude:  start.GetLatitude(),
		StartLongitude: start.GetLongitude(),
		EndLatitude:    end.GetLatitude(),
		EndLongitude:   end.GetLongitude(),
		Price:          req.GetPrice(),
	})
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Trip(ride), nil
}
