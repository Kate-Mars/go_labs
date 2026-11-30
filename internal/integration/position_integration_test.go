//go:build integration

package integration_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	"github.com/Kate-Mars/go_labs/internal/infra/postgres/transaction"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	repo "github.com/Kate-Mars/go_labs/internal/repository/trip"
	saveuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/save"
)

const (
	testLatitude  = 59.9
	testLongitude = 30.3
)

type positionMetricsStub struct{}

func (positionMetricsStub) IncPositionSaved(context.Context) {}

func setupPositionIntegration(t *testing.T) (*repo.Repo, *transaction.Manager, *pgxpool.Pool) {
	t.Helper()

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set")
	}

	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	t.Cleanup(pool.Close)

	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	return repo.New(pool), transaction.NewManager(pool), pool
}

func newPositionTestTrip() model.Trip {
	return model.Trip{
		ID:             uuid.New(),
		UserID:         uuid.New(),
		DriverID:       uuid.New(),
		StartLatitude:  testLatitude,
		StartLongitude: testLongitude,
		EndLatitude:    testLatitude,
		EndLongitude:   30.4,
		Price:          100,
		Status:         model.StatusActive,
		StartedAt:      time.Now().UTC(),
	}
}

func createPositionTestTrip(t *testing.T, r *repo.Repo, pool *pgxpool.Pool) model.Trip {
	t.Helper()

	tr := newPositionTestTrip()

	if err := r.Create(context.Background(), tr); err != nil {
		t.Fatalf("Create: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Errorf("cleanup begin: %v", err)
			return
		}

		defer func() {
			_ = tx.Rollback(ctx)
		}()

		queries := []string{
			"DELETE FROM trip_positions WHERE trip_id = $1",
			"DELETE FROM trip_status_history WHERE trip_id = $1",
			"DELETE FROM trips WHERE id = $1",
		}

		for _, query := range queries {
			if _, err := tx.Exec(ctx, query, tr.ID); err != nil {
				t.Errorf("cleanup: %v", err)
				return
			}
		}

		if err := tx.Commit(ctx); err != nil {
			t.Errorf("cleanup commit: %v", err)
		}
	})

	return tr
}

func positionInput(tripID uuid.UUID, at time.Time) saveuc.Input {
	return saveuc.Input{
		TripID:     tripID,
		Latitude:   testLatitude,
		Longitude:  testLongitude,
		RecordedAt: at,
	}
}

func TestPositionTransaction_Commits(t *testing.T) {
	r, txMgr, pool := setupPositionIntegration(t)
	ctx := context.Background()

	tr := createPositionTestTrip(t, r, pool)
	at := time.Now().UTC().Truncate(time.Microsecond)

	uc := saveuc.New(r, txMgr, positionMetricsStub{}, nil)

	saved, err := uc.Do(ctx, positionInput(tr.ID, at))
	if err != nil {
		t.Fatalf("SavePosition: %v", err)
	}

	positions, err := r.ListPositions(ctx, tr.ID)
	if err != nil {
		t.Fatalf("ListPositions: %v", err)
	}

	if len(positions) != 1 {
		t.Fatalf("positions count = %d, want 1", len(positions))
	}

	if positions[0].ID != saved.ID {
		t.Errorf("position ID = %v, want %v", positions[0].ID, saved.ID)
	}

	got, err := r.GetByID(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if got.LastPositionAt == nil {
		t.Fatal("LastPositionAt = nil")
	}

	if !got.LastPositionAt.Equal(at) {
		t.Errorf("LastPositionAt = %v, want %v", got.LastPositionAt, at)
	}
}

func TestPositionTransaction_Rollback(t *testing.T) {
	r, txMgr, pool := setupPositionIntegration(t)
	ctx := context.Background()

	tr := createPositionTestTrip(t, r, pool)
	at := time.Now().UTC().Truncate(time.Microsecond)

	uc := saveuc.New(r, txMgr, positionMetricsStub{}, nil)

	simulatedErr := errors.New("simulated failure after position save")

	err := txMgr.Do(ctx, func(txCtx context.Context) error {
		if _, err := uc.Do(txCtx, positionInput(tr.ID, at)); err != nil {
			return err
		}

		positions, err := r.ListPositions(txCtx, tr.ID)
		if err != nil {
			return err
		}

		if len(positions) != 1 {
			return errors.New("position was not inserted inside transaction")
		}

		got, err := r.GetByID(txCtx, tr.ID)
		if err != nil {
			return err
		}

		if got.LastPositionAt == nil || !got.LastPositionAt.Equal(at) {
			return errors.New("last_position_at was not updated inside transaction")
		}

		return simulatedErr
	})

	if !errors.Is(err, simulatedErr) {
		t.Fatalf("transaction error = %v, want simulated failure", err)
	}

	positions, err := r.ListPositions(ctx, tr.ID)
	if err != nil {
		t.Fatalf("ListPositions: %v", err)
	}

	if len(positions) != 0 {
		t.Errorf("positions after rollback = %d, want 0", len(positions))
	}

	got, err := r.GetByID(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if got.LastPositionAt != nil {
		t.Errorf("LastPositionAt after rollback = %v, want nil", got.LastPositionAt)
	}
}

func TestPositionTransaction_OlderPositionDoesNotOverwrite(t *testing.T) {
	r, txMgr, pool := setupPositionIntegration(t)
	ctx := context.Background()

	tr := createPositionTestTrip(t, r, pool)

	newer := time.Now().UTC().Truncate(time.Microsecond)
	older := newer.Add(-time.Minute)

	uc := saveuc.New(r, txMgr, positionMetricsStub{}, nil)

	for _, at := range []time.Time{newer, older} {
		if _, err := uc.Do(ctx, positionInput(tr.ID, at)); err != nil {
			t.Fatalf("SavePosition: %v", err)
		}
	}

	got, err := r.GetByID(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if got.LastPositionAt == nil {
		t.Fatal("LastPositionAt = nil")
	}

	if !got.LastPositionAt.Equal(newer) {
		t.Errorf("LastPositionAt = %v, want %v", got.LastPositionAt, newer)
	}

	positions, err := r.ListPositions(ctx, tr.ID)
	if err != nil {
		t.Fatalf("ListPositions: %v", err)
	}

	if len(positions) != 2 {
		t.Fatalf("positions count = %d, want 2", len(positions))
	}

	if !positions[0].RecordedAt.Equal(older) {
		t.Error("older position must be first")
	}

	if !positions[1].RecordedAt.Equal(newer) {
		t.Error("newer position must be second")
	}
}

func TestPositionTransaction_RejectsCompletedTrip(t *testing.T) {
	r, txMgr, pool := setupPositionIntegration(t)
	ctx := context.Background()

	tr := createPositionTestTrip(t, r, pool)

	if err := r.Finish(ctx, tr.ID, time.Now().UTC()); err != nil {
		t.Fatalf("Finish: %v", err)
	}

	uc := saveuc.New(r, txMgr, positionMetricsStub{}, nil)

	_, err := uc.Do(ctx, positionInput(tr.ID, time.Now().UTC()))

	if !errors.Is(err, trip.ErrAlreadyDone) {
		t.Fatalf("SavePosition error = %v, want ErrAlreadyDone", err)
	}

	positions, err := r.ListPositions(ctx, tr.ID)
	if err != nil {
		t.Fatalf("ListPositions: %v", err)
	}

	if len(positions) != 0 {
		t.Errorf("positions count = %d, want 0", len(positions))
	}

	got, err := r.GetByID(ctx, tr.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}

	if got.LastPositionAt != nil {
		t.Error("LastPositionAt must not change for completed trip")
	}
}

func TestPositionTransaction_LocksTripRow(t *testing.T) {
	r, txMgr, pool := setupPositionIntegration(t)
	ctx := context.Background()

	tr := createPositionTestTrip(t, r, pool)

	err := txMgr.Do(ctx, func(txCtx context.Context) error {
		if err := r.CheckTripActive(txCtx, tr.ID); err != nil {
			return err
		}

		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		probe, err := pool.Begin(probeCtx)
		if err != nil {
			return err
		}

		defer func() {
			_ = probe.Rollback(probeCtx)
		}()

		var status string

		err = probe.QueryRow(
			probeCtx,
			"SELECT status FROM trips WHERE id = $1 FOR UPDATE NOWAIT",
			tr.ID,
		).Scan(&status)

		var pgErr *pgconn.PgError

		if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
			return errors.New("expected row lock conflict")
		}

		return nil
	})
	if err != nil {
		t.Fatalf("row lock check: %v", err)
	}

	if err := r.Finish(ctx, tr.ID, time.Now().UTC()); err != nil {
		t.Fatalf("Finish after lock release: %v", err)
	}
}
