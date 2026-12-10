package create_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	"github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
)

type inboxStub struct{ inserted bool }

func (s inboxStub) InsertIfAbsent(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return s.inserted, nil
}

func TestCommandUsecase(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		inserted bool
		saveErr  error
	}{
		{name: "created", inserted: true}, {name: "duplicate"}, {name: "driver busy", inserted: true, saveErr: trip.ErrDriverBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repo := NewMocktripRepository(ctrl)
			metrics := NewMockmetrics(ctrl)
			if tc.inserted {
				repo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(tc.saveErr)
				if tc.saveErr == nil {
					repo.EXPECT().AppendStatusChange(gomock.Any(), gomock.Any()).Return(nil)
					metrics.EXPECT().IncCreated(gomock.Any())
				}
			}
			uc := create.NewCommandUsecase(create.New(repo, NewMockidempotencyRepository(ctrl), passthroughDo(ctrl), metrics), inboxStub{inserted: tc.inserted})
			got, err := uc.Do(context.Background(), uuid.New(), create.Input{UserID: uuid.New(), DriverID: uuid.New(), Price: 100})
			if !errors.Is(err, tc.saveErr) || got != (tc.inserted && tc.saveErr == nil) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}
