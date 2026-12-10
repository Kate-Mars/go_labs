package create

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
)

type commandRepository interface {
	InsertIfAbsent(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}

type CommandUsecase struct {
	create *Usecase
	inbox  commandRepository
}

func NewCommandUsecase(create *Usecase, inbox commandRepository) *CommandUsecase {
	return &CommandUsecase{create: create, inbox: inbox}
}

// Do returns true only after a new trip and its inbox record are committed.
func (u *CommandUsecase) Do(ctx context.Context, commandID uuid.UUID, in Input) (bool, error) {
	if commandID == uuid.Nil {
		return false, &trip.ValidationError{Field: "command_id", Message: "is required"}
	}
	if err := validate(in); err != nil {
		return false, err
	}
	t := toModelTrip(in, time.Now().UTC())
	var inserted bool
	err := u.create.txManager.Do(ctx, func(ctx context.Context) error {
		var err error
		inserted, err = u.inbox.InsertIfAbsent(ctx, commandID, t.ID)
		if err != nil || !inserted {
			return err
		}
		return u.create.persistTrip(ctx, t)
	})
	if err != nil {
		return false, err
	}
	if inserted {
		u.create.metrics.IncCreated(ctx)
	}
	return inserted, nil
}
