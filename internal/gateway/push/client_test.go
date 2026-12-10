package push

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestRequestPosition(t *testing.T) {
	for _, status := range []int{http.StatusAccepted, http.StatusBadRequest, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			driver, trip := uuid.New(), uuid.New()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got request
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
				}
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/push" || got.ID == "" || got.Recipient != driver || got.Data["trip_id"] != trip.String() || got.Kind != "REQUEST_POSITION" {
					t.Errorf("unexpected request: %+v", got)
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			client, err := New(server.URL, time.Second, noop.NewTracerProvider())
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			err = client.RequestPosition(t.Context(), driver, trip)
			if status == http.StatusAccepted {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var statusErr StatusError
			if !errors.As(err, &statusErr) || statusErr.Code != status {
				t.Fatalf("status error = %v, want %d", err, status)
			}
		})
	}
}
