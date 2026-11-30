package positions

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/generated"
	"github.com/maksimkasimovhse/TripGo/internal/http/domainerror"
	"github.com/maksimkasimovhse/TripGo/internal/http/respond"
	triphttp "github.com/maksimkasimovhse/TripGo/internal/http/trip"
)

type Handler struct {
	logger *slog.Logger
	uc     usecase
}

func New(logger *slog.Logger, uc usecase) *Handler {
	return &Handler{logger: logger, uc: uc}
}

type positionInput struct {
	Coordinates struct {
		Latitude  *float64
		Longitude *float64
	} `json:"coordinates"`
	RecordedAt time.Time `json:"recorded_at"`
}

func (h *Handler) CreateTripPosition(w http.ResponseWriter, r *http.Request, id api.TripId) {
	var input positionInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, triphttp.MaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil || input.Coordinates.Latitude == nil || input.Coordinates.Longitude == nil {
		respond.WriteInvalidRequest(w, r, h.logger, "Expected coordinates and recorded_at")
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		respond.WriteInvalidRequest(w, r, h.logger, "Expected one JSON object")
		return
	}
	p, err := h.uc.Save(r.Context(), trip.Position{TripID: id, Latitude: *input.Coordinates.Latitude, Longitude: *input.Coordinates.Longitude, RecordedAt: input.RecordedAt})
	if err != nil {
		h.problem(w, r, err)
		return
	}
	respond.WriteJSON(w, r, h.logger, http.StatusCreated, toAPI(p))
}

func (h *Handler) ListTripPositions(w http.ResponseWriter, r *http.Request, id api.TripId) {
	points, err := h.uc.List(r.Context(), id)
	if err != nil {
		h.problem(w, r, err)
		return
	}
	result := make([]api.TripPosition, 0, len(points))
	for _, p := range points {
		result = append(result, toAPI(p))
	}
	respond.WriteJSON(w, r, h.logger, http.StatusOK, api.TripPositionsResponse{Positions: result})
}

func (h *Handler) problem(w http.ResponseWriter, r *http.Request, err error) {
	status, body := domainerror.Problem(err)
	if status >= http.StatusInternalServerError {
		h.logger.ErrorContext(r.Context(), "position request failed", "error", err)
	}
	respond.WriteProblemBody(w, r, h.logger, status, body)
}

func toAPI(p trip.Position) api.TripPosition {
	return api.TripPosition{Id: p.ID, TripId: p.TripID, Coordinates: api.Coordinates{Latitude: p.Latitude, Longitude: p.Longitude}, RecordedAt: p.RecordedAt}
}
