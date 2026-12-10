package create_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	"github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
)

func TestCreate_TransactionFailure(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	tx := NewMocktxManager(ctrl)
	want := errors.New("transaction failed")
	tx.EXPECT().Do(gomock.Any(), gomock.Any()).Return(want)
	uc := create.New(NewMocktripRepository(ctrl), NewMockidempotencyRepository(ctrl), tx, NewMockmetrics(ctrl))

	out, err := uc.Do(context.Background(), create.Input{UserID: uuid.New(), DriverID: uuid.New()})
	if !errors.Is(err, want) || out.Created || out.Trip.ID != uuid.Nil {
		t.Fatalf("out = %+v, err = %v; want empty output and %v", out, err, want)
	}
}

func TestCreate_IdempotencyWriteFailures(t *testing.T) {
	t.Parallel()

	want := errors.New("repository failed")
	tests := []struct {
		name  string
		setup func(*MocktripRepository, *MockidempotencyRepository)
	}{
		{
			name: "insert idempotency key",
			setup: func(_ *MocktripRepository, idem *MockidempotencyRepository) {
				idem.EXPECT().InsertIfAbsent(gomock.Any(), gomock.Any()).Return(false, want)
			},
		},
		{
			name: "create trip",
			setup: func(repo *MocktripRepository, idem *MockidempotencyRepository) {
				gomock.InOrder(
					idem.EXPECT().InsertIfAbsent(gomock.Any(), gomock.Any()).Return(true, nil),
					repo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(want),
				)
			},
		},
		{
			name: "append status change",
			setup: func(repo *MocktripRepository, idem *MockidempotencyRepository) {
				gomock.InOrder(
					idem.EXPECT().InsertIfAbsent(gomock.Any(), gomock.Any()).Return(true, nil),
					repo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil),
					repo.EXPECT().AppendStatusChange(gomock.Any(), gomock.Any()).Return(want),
				)
			},
		},
		{
			name: "set trip ID",
			setup: func(repo *MocktripRepository, idem *MockidempotencyRepository) {
				gomock.InOrder(
					idem.EXPECT().InsertIfAbsent(gomock.Any(), gomock.Any()).Return(true, nil),
					repo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil),
					repo.EXPECT().AppendStatusChange(gomock.Any(), gomock.Any()).Return(nil),
					idem.EXPECT().SetTripID(gomock.Any(), gomock.Any(), gomock.Any()).Return(want),
				)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			repo := NewMocktripRepository(ctrl)
			idem := NewMockidempotencyRepository(ctrl)
			tc.setup(repo, idem)
			uc := create.New(repo, idem, passthroughDo(ctrl), NewMockmetrics(ctrl))
			key := uuid.New()

			out, err := uc.Do(context.Background(), create.Input{
				UserID: uuid.New(), DriverID: uuid.New(), IdempotencyKey: &key,
			})
			if !errors.Is(err, want) || out.Created || out.Trip.ID != uuid.Nil {
				t.Fatalf("out = %+v, err = %v; want empty output and %v", out, err, want)
			}
		})
	}
}

func TestCreate_IdempotencyMissingTrip(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		rec  *model.IdempotencyRecord
	}{
		{name: "missing record"},
		{name: "missing trip ID", rec: &model.IdempotencyRecord{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			idem := NewMockidempotencyRepository(ctrl)
			key := uuid.New()
			gomock.InOrder(
				idem.EXPECT().InsertIfAbsent(gomock.Any(), gomock.Any()).Return(false, nil),
				idem.EXPECT().Get(gomock.Any(), key).Return(tc.rec, nil),
			)
			uc := create.New(NewMocktripRepository(ctrl), idem, passthroughDo(ctrl), NewMockmetrics(ctrl))

			out, err := uc.Do(context.Background(), create.Input{
				UserID: uuid.New(), DriverID: uuid.New(), IdempotencyKey: &key,
			})
			if !errors.Is(err, trip.ErrIdempotencyConflict) || out.Created || out.Trip.ID != uuid.Nil {
				t.Fatalf("out = %+v, err = %v; want empty output and idempotency conflict", out, err)
			}
		})
	}
}
