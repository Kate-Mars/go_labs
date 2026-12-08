package positions

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type staleRepo interface {
	FindStale(ctx context.Context, staleAfter time.Duration, limit int, after *model.StaleTrip) ([]model.StaleTrip, error)
}

type Scanner struct {
	log        *slog.Logger
	repo       staleRepo
	queue      *Queue
	metrics    *telemetry.BusinessMetrics
	interval   time.Duration
	staleAfter time.Duration
	batchSize  int
	newTicker  func(time.Duration) Ticker
}

func NewScanner(log *slog.Logger, repo staleRepo, q *Queue, m *telemetry.BusinessMetrics, interval, staleAfter time.Duration, batchSize int) *Scanner {
	return &Scanner{
		log:        log,
		repo:       repo,
		queue:      q,
		metrics:    m,
		interval:   interval,
		staleAfter: staleAfter,
		newTicker:  newRealTicker,
		batchSize:  batchSize,
	}
}

func (s *Scanner) Run(ctx context.Context) {
	ticker := s.newTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			if ctx.Err() != nil {
				return
			}
			s.scan(ctx)
		}
	}
}

func (s *Scanner) scan(ctx context.Context) {
	ctx, span := otel.Tracer("trip-service/positions").
		Start(ctx, "positions.scan")
	defer span.End()

	var rowsRead int
	defer func() {
		span.SetAttributes(attribute.Int("positions.stale_count", rowsRead))
		if s.metrics != nil {
			s.metrics.RecordStaleRowsRead(ctx, int64(rowsRead))
		}
	}()
	var after *model.StaleTrip
	for ctx.Err() == nil {
		batch, err := s.repo.FindStale(ctx, s.staleAfter, s.batchSize, after)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "find stale trips failed")
			s.log.Error("find stale trips failed", "err", err)
			return
		}
		rowsRead += len(batch)
		if s.enqueueBatch(ctx, span, batch) || len(batch) < s.batchSize {
			span.SetStatus(codes.Ok, "")
			return
		}
		after = &batch[len(batch)-1]
	}
}

func (s *Scanner) enqueueBatch(ctx context.Context, span trace.Span, batch []model.StaleTrip) bool {
	for _, t := range batch {
		if ctx.Err() != nil {
			return true
		}
		result, evicted := s.queue.tryEnqueue(t, span.SpanContext())
		if s.metrics != nil {
			s.metrics.IncStaleCheck(ctx, result)
		}
		switch result {
		case enqueueDropped:
			s.logDropped(t)
			return true
		case enqueueQueued:
			if s.metrics != nil {
				if g := s.metrics.QueueGauge(); g != nil {
					g.Record(ctx, int64(s.queue.Len()))
				}
			}
		}
		if evicted != nil {
			if s.metrics != nil {
				s.metrics.IncStaleCheck(ctx, enqueueDropped)
			}
			s.logDropped(evicted.StaleTrip)
			return true
		}
	}
	return false
}

func (s *Scanner) logDropped(t model.StaleTrip) {
	s.log.Warn("queue is full, dropping stale trip", "trip_id", t.TripID, "driver_id", t.DriverID)
}
