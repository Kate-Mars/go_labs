//go:build integration

package trip_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Kate-Mars/go_labs/internal/infra/postgres/transaction"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	repo "github.com/Kate-Mars/go_labs/internal/repository/trip"
)

func TestRepo_FindStaleBatchSameTimestamp(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	r := repo.New(pool)
	rollback := errors.New("rollback test fixtures")
	err = transaction.NewManager(pool).Do(ctx, func(ctx context.Context) error {
		at := time.Now().UTC().Truncate(time.Microsecond).Add(-365 * 24 * time.Hour)
		prefix := uuid.New()
		ids := []uuid.UUID{prefix, prefix, prefix}
		for i, suffix := range []byte{1, 2, 3} {
			ids[i][15] = suffix
		}
		for i := len(ids) - 1; i >= 0; i-- {
			tr := newTrip(uuid.New())
			tr.ID = ids[i]
			tr.StartedAt = at
			if err := r.Create(ctx, tr); err != nil {
				return err
			}
		}
		prefix[15] = 0
		after := model.StaleTrip{StaleSince: at, TripID: prefix}
		first, err := r.FindStale(ctx, time.Minute, 2, &after)
		if err != nil {
			return err
		}
		if len(first) != 2 || first[0].TripID != ids[0] || first[1].TripID != ids[1] {
			return errors.New("first page did not preserve stable ID order")
		}
		second, err := r.FindStale(ctx, time.Minute, 1, &first[1])
		if err != nil {
			return err
		}
		if len(second) != 1 || second[0].TripID != ids[2] {
			return errors.New("row lost or repeated across page boundary")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("keyset pagination: %v", err)
	}
}
