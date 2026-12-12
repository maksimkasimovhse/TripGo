package positions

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
	Save(context.Context, trip.Position) (trip.Position, error)
	ListFiltered(context.Context, uuid.UUID, trip.PositionFilter) ([]trip.Position, error)
}

type Handler struct {
	uc usecase
}

func New(uc usecase) Handler {
	return Handler{uc: uc}
}

func (h Handler) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	id, err := uuid.Parse(req.GetTripId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "trip_id must be a UUID")
	}
	coords := req.GetCoordinates()
	if coords == nil {
		return nil, status.Error(codes.InvalidArgument, "coordinates are required")
	}
	recordedAt := req.GetRecordedAt()
	if err := recordedAt.CheckValid(); err != nil {
		return nil, status.Error(codes.InvalidArgument, "recorded_at must be a valid timestamp")
	}

	point, err := h.uc.Save(ctx, trip.Position{
		TripID:     id,
		Latitude:   coords.GetLatitude(),
		Longitude:  coords.GetLongitude(),
		RecordedAt: recordedAt.AsTime(),
	})
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Position(point), nil
}

func (h Handler) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	id, err := uuid.Parse(req.GetTripId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "trip_id must be a UUID")
	}

	filter := trip.PositionFilter{Limit: req.GetLimit()}
	if from := req.GetFrom(); from != nil {
		if err := from.CheckValid(); err != nil {
			return nil, status.Error(codes.InvalidArgument, "from must be a valid timestamp")
		}
		at := from.AsTime()
		filter.From = &at
	}
	if to := req.GetTo(); to != nil {
		if err := to.CheckValid(); err != nil {
			return nil, status.Error(codes.InvalidArgument, "to must be a valid timestamp")
		}
		at := to.AsTime()
		filter.To = &at
	}

	points, err := h.uc.ListFiltered(ctx, id, filter)
	if err != nil {
		return nil, domainerror.Status(err)
	}

	response := &tripv1.ListPositionsResponse{Positions: make([]*tripv1.Position, 0, len(points))}
	for _, point := range points {
		response.Positions = append(response.Positions, convert.Position(point))
	}
	return response, nil
}
