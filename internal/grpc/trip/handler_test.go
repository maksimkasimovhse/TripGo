package tripgrpc_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/generated/trip/v1"
	tripgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip"
	creategrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/create"
	finishgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/finish"
	getgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/get"
	positionsgrpc "github.com/maksimkasimovhse/TripGo/internal/grpc/trip/positions"
	createuc "github.com/maksimkasimovhse/TripGo/internal/usecase/trip/create"
)

type usecases struct {
	err         error
	ride        trip.Trip
	point       trip.Position
	createInput createuc.Input
	getID       uuid.UUID
	finishID    uuid.UUID
	saveInput   trip.Position
	listID      uuid.UUID
	listFilter  trip.PositionFilter
}

func (u *usecases) Create(_ context.Context, input createuc.Input) (trip.Trip, error) {
	u.createInput = input
	ride := u.ride
	ride.ID = input.ID
	return ride, u.err
}

func (u *usecases) Get(_ context.Context, id uuid.UUID) (trip.Trip, error) {
	u.getID = id
	return u.ride, u.err
}

func (u *usecases) Finish(_ context.Context, id uuid.UUID) (trip.Trip, error) {
	u.finishID = id
	return u.ride, u.err
}

func (u *usecases) Save(_ context.Context, point trip.Position) (trip.Position, error) {
	u.saveInput = point
	return u.point, u.err
}

func (u *usecases) ListFiltered(_ context.Context, id uuid.UUID, filter trip.PositionFilter) ([]trip.Position, error) {
	u.listID = id
	u.listFilter = filter
	return []trip.Position{u.point}, u.err
}

func newHandler(u *usecases) *tripgrpc.Handler {
	return tripgrpc.New(creategrpc.New(u), getgrpc.New(u), finishgrpc.New(u), positionsgrpc.New(u))
}

func assertMessage(t *testing.T, got, want proto.Message, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(got, want) {
		t.Errorf("response = %v, want %v", got, want)
	}
}

func TestTripRPCs(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	finishedAt := at.Add(time.Minute)
	ride := trip.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
		StartLatitude: 59.9, StartLongitude: 30.3, EndLatitude: 60, EndLongitude: 30.5,
		Price: 500, Status: trip.StatusActive, StartedAt: at,
	}
	point := trip.Position{ID: 1, TripID: ride.ID, Latitude: 59.95, Longitude: 30.4, RecordedAt: at}
	wantTrip := &tripv1.Trip{
		Id: ride.ID.String(), UserId: ride.UserID.String(), DriverId: ride.DriverID.String(),
		StartPoint: &tripv1.Coordinates{Latitude: ride.StartLatitude, Longitude: ride.StartLongitude},
		EndPoint:   &tripv1.Coordinates{Latitude: ride.EndLatitude, Longitude: ride.EndLongitude},
		Price:      ride.Price, Status: tripv1.TripStatus_TRIP_STATUS_ACTIVE, StartedAt: timestamppb.New(at),
	}
	wantPoint := &tripv1.Position{
		Id: point.ID, TripId: ride.ID.String(), RecordedAt: timestamppb.New(at),
		Coordinates: &tripv1.Coordinates{Latitude: point.Latitude, Longitude: point.Longitude},
	}

	t.Run("CreateTrip", func(t *testing.T) {
		u := &usecases{ride: ride}
		got, err := newHandler(u).CreateTrip(t.Context(), &tripv1.CreateTripRequest{
			UserId: wantTrip.UserId, DriverId: wantTrip.DriverId,
			StartPoint: wantTrip.StartPoint, EndPoint: wantTrip.EndPoint, Price: wantTrip.Price,
		})
		if u.createInput.ID == uuid.Nil {
			t.Fatal("Create did not receive a generated ID")
		}
		want := createuc.Input{
			ID: u.createInput.ID, UserID: ride.UserID, DriverID: ride.DriverID,
			StartLatitude: ride.StartLatitude, StartLongitude: ride.StartLongitude,
			EndLatitude: ride.EndLatitude, EndLongitude: ride.EndLongitude, Price: ride.Price,
		}
		if u.createInput != want {
			t.Errorf("create input = %+v, want %+v", u.createInput, want)
		}
		response := proto.CloneOf(wantTrip)
		response.Id = u.createInput.ID.String()
		assertMessage(t, got, response, err)
	})
	t.Run("GetTrip", func(t *testing.T) {
		u := &usecases{ride: ride}
		got, err := newHandler(u).GetTrip(t.Context(), &tripv1.GetTripRequest{TripId: ride.ID.String()})
		assertMessage(t, got, wantTrip, err)
		if u.getID != ride.ID {
			t.Errorf("get ID = %v, want %v", u.getID, ride.ID)
		}
	})
	t.Run("FinishTrip", func(t *testing.T) {
		u := &usecases{ride: ride}
		u.ride.Status = trip.StatusCompleted
		u.ride.FinishedAt = &finishedAt
		got, err := newHandler(u).FinishTrip(t.Context(), &tripv1.FinishTripRequest{TripId: ride.ID.String()})
		want := proto.CloneOf(wantTrip)
		want.Status = tripv1.TripStatus_TRIP_STATUS_COMPLETED
		want.FinishedAt = timestamppb.New(finishedAt)
		assertMessage(t, got, want, err)
		if u.finishID != ride.ID {
			t.Errorf("finish ID = %v, want %v", u.finishID, ride.ID)
		}
	})
	t.Run("AddPosition", func(t *testing.T) {
		u := &usecases{point: point}
		got, err := newHandler(u).AddPosition(t.Context(), &tripv1.AddPositionRequest{
			TripId: wantPoint.TripId, Coordinates: wantPoint.Coordinates, RecordedAt: wantPoint.RecordedAt,
		})
		assertMessage(t, got, wantPoint, err)
		want := point
		want.ID = 0
		if !u.saveInput.RecordedAt.Equal(want.RecordedAt) {
			t.Errorf("recorded_at = %v, want %v", u.saveInput.RecordedAt, want.RecordedAt)
		}
		u.saveInput.RecordedAt = want.RecordedAt
		if u.saveInput != want {
			t.Errorf("save input = %+v, want %+v", u.saveInput, want)
		}
	})
	t.Run("ListPositions", func(t *testing.T) {
		u := &usecases{point: point}
		got, err := newHandler(u).ListPositions(t.Context(), &tripv1.ListPositionsRequest{
			TripId: ride.ID.String(), From: timestamppb.New(at), To: timestamppb.New(finishedAt), Limit: 1,
		})
		assertMessage(t, got, &tripv1.ListPositionsResponse{Positions: []*tripv1.Position{wantPoint}}, err)
		filter := u.listFilter
		if u.listID != ride.ID || filter.Limit != 1 || filter.From == nil || !filter.From.Equal(at) ||
			filter.To == nil || !filter.To.Equal(finishedAt) {
			t.Errorf("list received ID %v, filter %+v", u.listID, filter)
		}
	})
}

func TestTripRPCDomainErrors(t *testing.T) {
	id := uuid.NewString()
	coords := &tripv1.Coordinates{}
	methods := []struct {
		name string
		call func(context.Context, *tripgrpc.Handler) error
	}{
		{"CreateTrip", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.CreateTrip(ctx, &tripv1.CreateTripRequest{UserId: id, DriverId: id, StartPoint: coords, EndPoint: coords})
			return err
		}},
		{"GetTrip", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.GetTrip(ctx, &tripv1.GetTripRequest{TripId: id})
			return err
		}},
		{"FinishTrip", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.FinishTrip(ctx, &tripv1.FinishTripRequest{TripId: id})
			return err
		}},
		{"AddPosition", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.AddPosition(ctx, &tripv1.AddPositionRequest{TripId: id, Coordinates: coords, RecordedAt: timestamppb.Now()})
			return err
		}},
		{"ListPositions", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.ListPositions(ctx, &tripv1.ListPositionsRequest{TripId: id})
			return err
		}},
	}
	tests := []struct {
		err  error
		code codes.Code
	}{
		{&trip.ValidationError{Field: "price", Message: "must be non-negative"}, codes.InvalidArgument},
		{trip.ErrTripNotFound, codes.NotFound},
		{trip.ErrTripCompleted, codes.FailedPrecondition},
		{trip.ErrDriverBusy, codes.AlreadyExists},
		{errors.New("private database detail"), codes.Internal},
	}
	for _, method := range methods {
		for _, tt := range tests {
			t.Run(method.name+"/"+tt.code.String(), func(t *testing.T) {
				h := newHandler(&usecases{err: fmt.Errorf("usecase: %w", tt.err)})
				err := method.call(t.Context(), h)
				if status.Code(err) != tt.code {
					t.Fatalf("RPC error = %v, want %v", err, tt.code)
				}
				if tt.code == codes.Internal && status.Convert(err).Message() != "internal server error" {
					t.Errorf("unexpected internal error message: %v", err)
				}
			})
		}
	}
}

func TestTripRPCInvalidRequests(t *testing.T) {
	const invalidID = "invalid"
	id := uuid.NewString()
	coords := &tripv1.Coordinates{}
	tests := []struct {
		name string
		call func(context.Context, *tripgrpc.Handler) error
	}{
		{"create/invalid UUID", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.CreateTrip(ctx, &tripv1.CreateTripRequest{UserId: invalidID})
			return err
		}},
		{"create/missing coordinates", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.CreateTrip(ctx, &tripv1.CreateTripRequest{UserId: id, DriverId: id})
			return err
		}},
		{"get/invalid UUID", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.GetTrip(ctx, &tripv1.GetTripRequest{TripId: invalidID})
			return err
		}},
		{"finish/invalid UUID", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.FinishTrip(ctx, &tripv1.FinishTripRequest{TripId: invalidID})
			return err
		}},
		{"add/missing timestamp", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.AddPosition(ctx, &tripv1.AddPositionRequest{TripId: id, Coordinates: coords})
			return err
		}},
		{"list/invalid bound", func(ctx context.Context, h *tripgrpc.Handler) error {
			_, err := h.ListPositions(ctx, &tripv1.ListPositionsRequest{TripId: id, From: &timestamppb.Timestamp{Nanos: -1}})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHandler(&usecases{err: errors.New("usecase must not run")})
			if err := tt.call(t.Context(), h); status.Code(err) != codes.InvalidArgument {
				t.Fatalf("RPC error = %v, want InvalidArgument", err)
			}
		})
	}
}
