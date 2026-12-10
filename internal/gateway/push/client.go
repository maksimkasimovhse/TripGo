package push

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type Client struct {
	endpoint string
	client   *http.Client
}

type request struct {
	ID        string            `json:"request_id"`
	Recipient uuid.UUID         `json:"recipient_id"`
	Kind      string            `json:"kind"`
	Data      map[string]string `json:"data"`
}

type StatusError struct{ Code int }

func (e StatusError) Error() string { return fmt.Sprintf("Push Service returned HTTP %d", e.Code) }

func New(baseURL string, timeout time.Duration, tracer trace.TracerProvider) (*Client, error) {
	base, err := url.Parse(baseURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("PUSH_HTTP_URL must be an absolute HTTP or HTTPS URL")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	client := &http.Client{
		Timeout: timeout, Transport: otelhttp.NewTransport(transport,
			otelhttp.WithTracerProvider(tracer), otelhttp.WithPropagators(propagation.TraceContext{})),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Client{endpoint: base.JoinPath("api/v1/push").String(), client: client}, nil
}

func (c *Client) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	body, err := json.Marshal(request{ID: uuid.NewString(), Recipient: driverID, Kind: "REQUEST_POSITION", Data: map[string]string{"trip_id": tripID.String()}})
	if err != nil {
		return fmt.Errorf("encode push request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build push request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("send position push: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return StatusError{Code: resp.StatusCode}
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)); err != nil {
		return fmt.Errorf("read push response: %w", err)
	}
	return nil
}

func (c *Client) Close() { c.client.CloseIdleConnections() }
