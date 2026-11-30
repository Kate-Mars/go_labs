package positions

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

type staleRepo interface {
	FindStale(ctx context.Context, staleAfter time.Duration) ([]model.StaleTrip, error)
}

type Scanner struct {
	log        *slog.Logger
	repo       staleRepo
	queue      *Queue
	metrics    *telemetry.BusinessMetrics
	interval   time.Duration
	staleAfter time.Duration
	newTicker  func(time.Duration) Ticker
}

func NewScanner(log *slog.Logger, repo staleRepo, q *Queue, m *telemetry.BusinessMetrics, interval, staleAfter time.Duration) *Scanner {
	return &Scanner{
		log:        log,
		repo:       repo,
		queue:      q,
		metrics:    m,
		interval:   interval,
		staleAfter: staleAfter,
		newTicker:  newRealTicker,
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

	stale, err := s.repo.FindStale(ctx, s.staleAfter)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "find stale trips failed")

		s.log.Error("find stale trips failed", "err", err)
		return
	}

	span.SetAttributes(
		attribute.Int("positions.stale_count", len(stale)),
	)

	for _, t := range stale {
		result := s.queue.tryEnqueue(t, span.SpanContext())

		if s.metrics != nil {
			s.metrics.IncStaleCheck(ctx, result)
		}

		switch result {
		case "queued":
			if s.metrics != nil {
				if g := s.metrics.QueueGauge(); g != nil {
					g.Record(ctx, int64(s.queue.Len()))
				}
			}
		case enqueueDropped:
			s.log.Warn(
				"queue is full, dropping stale trip",
				"trip_id", t.TripID,
				"driver_id", t.DriverID,
			)
		}
	}

	span.SetStatus(codes.Ok, "")
}
