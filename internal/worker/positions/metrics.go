package positions

import (
	"errors"

	"go.opentelemetry.io/otel/metric"
)

const (
	queued    = "queued"
	duplicate = "duplicate"
	dropped   = "dropped"
	success   = "success"
	failed    = "error"
)

type Metrics struct {
	checks   metric.Int64Counter
	rows     metric.Int64Histogram
	requests metric.Int64Counter
	duration metric.Float64Histogram
	queue    metric.Int64Gauge
	active   metric.Int64Gauge
}

func NewMetrics(meter metric.Meter) (Metrics, error) {
	checks, e1 := meter.Int64Counter("tripgo.stale_checks")
	requests, e2 := meter.Int64Counter("tripgo.position_requests")
	duration, e3 := meter.Float64Histogram("tripgo.position_requests.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10))
	queue, e4 := meter.Int64Gauge("tripgo.position_requests.queue.size")
	active, e5 := meter.Int64Gauge("tripgo.position_requests.workers.active")
	rows, e6 := meter.Int64Histogram("tripgo.stale_checks.rows_read")
	return Metrics{rows: rows, checks: checks, requests: requests, duration: duration, queue: queue, active: active}, errors.Join(e1, e2, e3, e4, e5, e6)
}
