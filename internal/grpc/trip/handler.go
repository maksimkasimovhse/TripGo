package tripgrpc

import (
	"context"

	"github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/create"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/finish"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/get"
	"github.com/maksimkasimovhse/TripGo/internal/grpc/trip/positions"
)

type Handler struct {
	tripv1.UnimplementedTripServiceServer
	create    create.Handler
	get       get.Handler
	finish    finish.Handler
	positions positions.Handler
}

func New(create create.Handler, get get.Handler, finish finish.Handler, positions positions.Handler) *Handler {
	return &Handler{create: create, get: get, finish: finish, positions: positions}
}

var _ tripv1.TripServiceServer = (*Handler)(nil)

func (h *Handler) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return h.create.CreateTrip(ctx, req)
}

func (h *Handler) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return h.get.GetTrip(ctx, req)
}

func (h *Handler) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return h.finish.FinishTrip(ctx, req)
}

func (h *Handler) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return h.positions.AddPosition(ctx, req)
}

func (h *Handler) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return h.positions.ListPositions(ctx, req)
}
