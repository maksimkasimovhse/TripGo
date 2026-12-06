package finish

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/domainerror"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/convert"
)

type usecase interface {
	Finish(context.Context, uuid.UUID) (trip.Trip, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) Handler {
	return Handler{uc: uc}
}

func (h Handler) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := uuid.Parse(req.GetTripId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "trip_id must be a UUID")
	}

	ride, err := h.uc.Finish(ctx, id)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Trip(ride), nil
}
