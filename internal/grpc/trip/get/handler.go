package get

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

type tripGetter interface {
	Get(context.Context, uuid.UUID) (trip.Trip, error)
}
type Handler struct {
	getter tripGetter
}

func New(getter tripGetter) Handler {
	return Handler{getter: getter}
}

func (h Handler) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	id, err := uuid.Parse(req.GetTripId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "trip_id must be a UUID")
	}

	ride, err := h.getter.Get(ctx, id)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Trip(ride), nil
}
