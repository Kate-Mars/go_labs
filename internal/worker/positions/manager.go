package positions

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Kate-Mars/go_labs/internal/infra/telemetry"
)

type Manager struct {
	log     *slog.Logger
	scanner *Scanner
	queue   *Queue
	worker  *Worker
	workers int32
	metrics *telemetry.BusinessMetrics

	scanCancel    context.CancelFunc
	workersCancel context.CancelFunc

	scanDone chan struct{}
	stopDone chan struct{}
	stopOnce sync.Once
}

func NewManager(
	log *slog.Logger,
	repo staleRepo,
	gw PushGateway,
	metrics *telemetry.BusinessMetrics,
	checkInterval, staleAfter time.Duration,
	workers int32,
	queueSize int32,
	batchSize int32,
	pushTimeout time.Duration,
) *Manager {
	q := NewQueue(int(queueSize))
	scanner := NewScanner(log, repo, q, metrics, checkInterval, staleAfter, int(batchSize))
	worker := NewWorker(log, q, gw, metrics, pushTimeout)

	return &Manager{
		log:     log,
		scanner: scanner,
		queue:   q,
		worker:  worker,
		workers: workers,
		metrics: metrics,
	}
}

func (m *Manager) Start(parentCtx context.Context) {
	scanCtx, scanCancel := context.WithCancel(parentCtx)
	workersCtx, workersCancel := context.WithCancel(parentCtx)

	m.scanCancel = scanCancel
	m.workersCancel = workersCancel
	m.scanDone = make(chan struct{})
	m.stopDone = make(chan struct{})

	go func() {
		defer close(m.scanDone)
		defer scanCancel()

		m.scanner.Run(scanCtx)
	}()

	waitWorkers := Start(workersCtx, int(m.workers), m.worker)

	go func() {
		defer close(m.stopDone)
		defer workersCancel()

		<-m.scanDone

		m.queue.Close()
		waitWorkers()
	}()
}

func (m *Manager) Stop(ctx context.Context) error {
	if m.scanCancel == nil {
		return nil
	}

	m.stopOnce.Do(m.scanCancel)

	select {
	case <-m.stopDone:
		return nil
	case <-ctx.Done():
		m.workersCancel()
		m.log.Warn("positions shutdown timeout", "err", ctx.Err())
		return ctx.Err()
	}
}

func (m *Manager) Cancel(tripID uuid.UUID) bool {
	if m.queue.Cancel(tripID) {
		if m.metrics != nil {
			m.metrics.IncPositionRequest(context.Background(), "cancelled")
			if g := m.metrics.QueueGauge(); g != nil {
				g.Record(context.Background(), int64(m.queue.Len()))
			}
		}

		return true
	}

	return false
}
