package positions

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/maksimkasimovhse/TripGo/internal/domain/trip"
)

type Config struct {
	Workers    int
	BatchSize  int
	Priority   bool
	QueueSize  int
	StaleAfter time.Duration
	Timeout    time.Duration
}

type job struct {
	trip     trip.StaleTrip
	scan     trace.SpanContext
	canceled bool
	cancel   context.CancelFunc
}

type Pool struct {
	config  Config
	source  tripSource
	push    pushGateway
	logger  *slog.Logger
	tracer  trace.Tracer
	metrics Metrics
	queue   chan *job
	ordered []*job
	ready   *sync.Cond
	closed  bool

	mu      sync.Mutex
	pending map[uuid.UUID]*job
	active  int64

	stopScan    context.CancelFunc
	stopWorkers context.CancelFunc
	done        chan struct{}
}

func New(cfg Config, source tripSource, push pushGateway, logger *slog.Logger, tracer trace.Tracer, metrics Metrics) *Pool {
	pool := &Pool{
		config: cfg, source: source, push: push, logger: logger, tracer: tracer, metrics: metrics,
		queue: make(chan *job, cfg.QueueSize), pending: make(map[uuid.UUID]*job), done: make(chan struct{}),
	}
	pool.ready = sync.NewCond(&pool.mu)
	return pool
}

func (p *Pool) Start(ctx context.Context, ticks ticker) {
	scanCtx, stopScan := context.WithCancel(ctx)
	workerCtx, stopWorkers := context.WithCancel(context.WithoutCancel(ctx))
	p.stopScan, p.stopWorkers = stopScan, stopWorkers
	p.metrics.queue.Record(ctx, 0)
	p.metrics.active.Record(ctx, 0)
	var workers sync.WaitGroup
	for range p.config.Workers {
		workers.Go(func() {
			for task := p.take(); task != nil; task = p.take() {
				p.handle(workerCtx, task)
			}
		})
	}
	go func() {
		defer close(p.done)
		p.scan(scanCtx, ticks)
		p.mu.Lock()
		p.closed = true
		p.ready.Broadcast()
		p.mu.Unlock()
		workers.Wait()
		stopWorkers()
	}()
}

func (p *Pool) Stop(ctx context.Context) error {
	p.stopScan()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		p.stopWorkers()
		return ctx.Err()
	}
}

func (p *Pool) Cancel(ctx context.Context, id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if task := p.pending[id]; task != nil {
		task.canceled = true
		if p.config.Priority {
			if at := slices.Index(p.ordered, task); at >= 0 {
				p.ordered = slices.Delete(p.ordered, at, at+1)
				delete(p.pending, id)
				p.metrics.queue.Record(ctx, int64(p.queueSize()))
				p.metrics.requests.Add(ctx, 1, resultAttr(dropped))
			}
		}
		if task.cancel != nil {
			task.cancel()
		}
	}
}

func (p *Pool) scan(ctx context.Context, ticks ticker) {
	p.logger.InfoContext(ctx, "position scanner started")
	defer p.logger.InfoContext(ctx, "position scanner stopped")
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks.Ticks():
			if !ok || ctx.Err() != nil {
				return
			}
			p.check(ctx)
		}
	}
}

func (p *Pool) check(ctx context.Context) {
	ctx, span := p.tracer.Start(ctx, "positions.scan")
	defer span.End()
	if p.config.BatchSize > 0 {
		p.scanPages(ctx, span)
		return
	}
	trips, err := p.source.StaleTrips(ctx, p.config.StaleAfter)
	p.enqueueBatch(ctx, span, trips, err)
}

func (p *Pool) scanPages(ctx context.Context, span trace.Span) {
	var after *trip.StaleTrip
	var rows int64
	defer func() { p.metrics.rows.Record(ctx, rows) }()
	for ctx.Err() == nil {
		trips, err := p.source.StaleTripsPage(ctx, p.config.StaleAfter, after, p.config.BatchSize)
		rows += int64(len(trips))
		if !p.enqueueBatch(ctx, span, trips, err) || len(trips) < p.config.BatchSize {
			return
		}
		after = &trips[len(trips)-1]
	}
}

func (p *Pool) enqueueBatch(ctx context.Context, span trace.Span, trips []trip.StaleTrip, err error) bool {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "stale trip query failed")
		p.logger.ErrorContext(ctx, "scan stale trips failed", "error", err)
		return false
	}
	for _, trip := range trips {
		if ctx.Err() != nil {
			return false
		}
		result := p.enqueue(ctx, trip, span.SpanContext())
		p.metrics.checks.Add(ctx, 1, resultAttr(result))
		if result == dropped {
			p.metrics.requests.Add(ctx, 1, resultAttr(dropped))
			p.logger.WarnContext(ctx, "position request queue full", "trip_id", trip.ID)
			if p.config.BatchSize > 0 {
				return false
			}
		}
	}
	return true
}

func (p *Pool) enqueue(ctx context.Context, trip trip.StaleTrip, scan trace.SpanContext) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending[trip.ID] != nil {
		return duplicate
	}
	task := &job{trip: trip, scan: scan}
	if p.config.Priority {
		return p.enqueuePriority(ctx, task)
	}
	select {
	case p.queue <- task:
		p.pending[trip.ID] = task
		p.ready.Signal()
		p.metrics.queue.Record(ctx, int64(p.queueSize()))
		return queued
	default:
		return dropped
	}
}

func (p *Pool) queueSize() int {
	if p.config.Priority {
		return len(p.ordered)
	}
	return len(p.queue)
}

func (p *Pool) take() *job {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.queueSize() == 0 && !p.closed {
		p.ready.Wait()
	}
	if p.queueSize() == 0 {
		return nil
	}
	if !p.config.Priority {
		return <-p.queue
	}
	task := p.ordered[0]
	p.ordered = slices.Delete(p.ordered, 0, 1)
	return task
}

func (p *Pool) enqueuePriority(ctx context.Context, task *job) string {
	if len(p.ordered) == p.config.QueueSize {
		worst := p.ordered[len(p.ordered)-1]
		if compareJobs(task, worst) >= 0 {
			return dropped
		}
		p.ordered = slices.Delete(p.ordered, len(p.ordered)-1, len(p.ordered))
		delete(p.pending, worst.trip.ID)
		p.metrics.checks.Add(ctx, 1, resultAttr(dropped))
		p.metrics.requests.Add(ctx, 1, resultAttr(dropped))
		p.logger.WarnContext(ctx, "position request evicted", "trip_id", worst.trip.ID)
	}
	at, _ := slices.BinarySearchFunc(p.ordered, task, compareJobs)
	p.ordered = slices.Insert(p.ordered, at, task)
	p.pending[task.trip.ID] = task
	p.metrics.queue.Record(ctx, int64(p.queueSize()))
	p.ready.Signal()
	return queued
}

func compareJobs(a, b *job) int {
	if cmp := a.trip.LastActivity.Compare(b.trip.LastActivity); cmp != 0 {
		return cmp
	}
	return slices.Compare(a.trip.ID[:], b.trip.ID[:])
}

func (p *Pool) handle(ctx context.Context, task *job) {
	ctx, cancel := context.WithTimeout(ctx, p.config.Timeout)
	defer cancel()
	p.mu.Lock()
	task.cancel = cancel
	canceled := task.canceled
	p.metrics.queue.Record(ctx, int64(p.queueSize()))
	if !canceled {
		p.active++
		p.metrics.active.Record(ctx, p.active)
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.pending, task.trip.ID)
		if !canceled {
			p.active--
			p.metrics.active.Record(ctx, p.active)
		}
	}()
	if canceled || ctx.Err() != nil {
		p.metrics.requests.Add(ctx, 1, resultAttr(dropped))
		return
	}
	p.process(ctx, task)
}

func (p *Pool) process(ctx context.Context, task *job) {
	ctx, span := p.tracer.Start(ctx, "positions.request", trace.WithNewRoot(), trace.WithLinks(trace.Link{SpanContext: task.scan}))
	defer span.End()
	stale, err := p.source.IsStale(ctx, task.trip.ID, p.config.StaleAfter)
	if err != nil && ctx.Err() == nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "stale trip recheck failed")
		p.logger.ErrorContext(ctx, "recheck stale trip failed", "error", err)
	}
	if !stale || ctx.Err() != nil || err != nil {
		p.metrics.requests.Add(ctx, 1, resultAttr(dropped))
		return
	}
	started := time.Now()
	err = p.push.RequestPosition(ctx, task.trip.DriverID, task.trip.ID)
	result := success
	if err != nil {
		result = failed
		span.RecordError(err)
		span.SetStatus(codes.Error, "push request failed")
		p.logger.WarnContext(ctx, "position push failed", "trip_id", task.trip.ID, "error", err)
	}
	p.metrics.requests.Add(ctx, 1, resultAttr(result))
	p.metrics.duration.Record(ctx, time.Since(started).Seconds(), resultAttr(result))
}

func resultAttr(result string) metric.MeasurementOption {
	return metric.WithAttributes(attribute.String("result", result))
}
