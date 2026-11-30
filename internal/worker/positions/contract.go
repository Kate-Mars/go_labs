package positions

import (
	"context"

	"github.com/google/uuid"
)

type PushGateway interface {
	RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error
}
