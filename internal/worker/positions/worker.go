package positions

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
)

type Worker struct {
	log      *slog.Logger
	queue    *Queue
	gateway  PushGateway
	metrics  *telemetry.BusinessMetrics
	timeout  time.Duration
	active   atomic.Int64
	activeMu sync.Mutex
}

func NewWorker(log *slog.Logger, q *Queue, gw PushGateway, m *telemetry.BusinessMetrics, timeout time.Duration) *Worker {
	return &Worker{
		log:     log,
		queue:   q,
		gateway: gw,
		metrics: m,
		timeout: timeout,
	}
}

func (w *Worker) Run(ctx context.Context) {
	for {
		task, ok := w.queue.Take(ctx)
		if !ok {
			return
		}

		if w.metrics != nil {
			if g := w.metrics.QueueGauge(); g != nil {
				g.Record(ctx, int64(w.queue.Len()))
			}
		}

		if !w.queue.Begin(task) {
			if w.metrics != nil {
				w.metrics.IncPositionRequest(ctx, "cancelled")
			}

			continue
		}

		w.process(ctx, task)
		w.queue.Done(task)
	}
}

func (w *Worker) process(ctx context.Context, task Task) {
	defer func() {
		if recovered := recover(); recovered != nil {
			w.log.Error(
				"panic while processing position request",
				"panic", recovered,
				"stack", string(debug.Stack()),
				"trip_id", task.TripID,
				"driver_id", task.DriverID,
			)
			if w.metrics != nil {
				w.metrics.IncPositionRequest(ctx, "error")
			}
		}
	}()

	options := []trace.SpanStartOption{
		trace.WithNewRoot(),
		trace.WithAttributes(
			attribute.String("trip.id", task.TripID.String()),
			attribute.String("driver.id", task.DriverID.String()),
		),
	}

	if task.scanSpan.IsValid() {
		options = append(options, trace.WithLinks(
			trace.Link{SpanContext: task.scanSpan},
		))
	}

	ctx, span := otel.Tracer("trip-service/positions").
		Start(ctx, "positions.process", options...)
	defer span.End()

	w.updateActive(ctx, 1)
	defer w.updateActive(ctx, -1)

	reqCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()

	start := time.Now()

	err := w.gateway.RequestPosition(
		reqCtx,
		task.DriverID,
		task.TripID,
	)

	dur := time.Since(start).Seconds()

	result := "success"
	if err != nil {
		result = "error"
	}

	if w.metrics != nil {
		w.metrics.RecordPositionDuration(ctx, dur, result)
		w.metrics.IncPositionRequest(ctx, result)
	}

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "push request failed")

		w.log.Warn(
			"push request failed",
			"err", err,
			"trip_id", task.TripID,
			"driver_id", task.DriverID,
		)

		return
	}

	span.SetStatus(codes.Ok, "")
}

func (w *Worker) updateActive(ctx context.Context, delta int64) {
	w.activeMu.Lock()
	defer w.activeMu.Unlock()

	cur := w.active.Add(delta)
	if w.metrics != nil {
		if g := w.metrics.WorkersGauge(); g != nil {
			g.Record(ctx, cur)
		}
	}
}

func Start(ctx context.Context, n int, w *Worker) func() {
	var wg sync.WaitGroup

	wg.Add(n)

	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			w.Run(ctx)
		}()
	}

	return wg.Wait
}
