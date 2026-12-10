package processedcommands

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Kate-Mars/go_labs/internal/infra/postgres/txctx"
)

type Repo struct{}

func New() *Repo { return &Repo{} }

func (*Repo) InsertIfAbsent(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	tx, ok := txctx.FromContext(ctx)
	if !ok {
		return false, fmt.Errorf("processed command requires a transaction")
	}
	tag, err := tx.Exec(ctx, `INSERT INTO processed_commands (command_id, trip_id) VALUES ($1, $2) ON CONFLICT (command_id) DO NOTHING`, commandID, tripID)
	if err != nil {
		return false, fmt.Errorf("insert processed command: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
