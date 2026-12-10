package positions_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
	"github.com/maksimkasimovhse/TripGo/internal/generated"
	"github.com/maksimkasimovhse/TripGo/internal/http/trip/positions"
)

func TestCreatePosition(t *testing.T) {
	at := time.Date(2026, 8, 24, 12, 0, 5, 0, time.UTC)
	for _, tc := range []struct {
		name, body, problem string
		status              int
		err                 error
	}{
		{"created", validPoint, "", http.StatusCreated, nil},
		{"completed", validPoint, "trip_completed", http.StatusConflict, trip.ErrTripCompleted},
		{"missing", validPoint, "trip_not_found", http.StatusNotFound, trip.ErrTripNotFound},
		{"null coordinate", `{"coordinates":{"latitude":null,"longitude":0}}`, "invalid_request", http.StatusBadRequest, nil},
		{"invalid date", `{"coordinates":{"latitude":0,"longitude":0},"recorded_at":"yesterday"}`, "invalid_request", http.StatusBadRequest, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.New()
			uc := NewMockusecase(gomock.NewController(t))
			if tc.body == validPoint {
				input := trip.Position{TripID: id, RecordedAt: at}
				saved := input
				saved.ID = 42
				uc.EXPECT().Save(gomock.Any(), input).Return(saved, tc.err)
			}
			h := positions.New(slog.New(slog.DiscardHandler), uc)
			r := httptest.NewRequest(http.MethodPost, "/positions", strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			h.CreateTripPosition(w, r, id)
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			if tc.problem != "" {
				var problem api.Problem
				if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || problem.Code != tc.problem {
					t.Fatalf("problem = %+v, err %v", problem, err)
				}
			}
		})
	}
}

const validPoint = `{"coordinates":{"latitude":0,"longitude":0},"recorded_at":"2026-08-24T12:00:05Z"}`
