package finish_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	"github.com/Kate-Mars/go_labs/internal/usecase/trip/finish"
)

func passthroughDo(ctrl *gomock.Controller) *MocktxManager {
	m := NewMocktxManager(ctrl)
	m.EXPECT().Do(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
			return fn(ctx)
		})
	return m
}

type publisherStub struct {
	calls int
	trip  model.Trip
	err   error
}

func (p *publisherStub) PublishCompleted(_ context.Context, trip model.Trip) error {
	p.calls++
	p.trip = trip
	return p.err
}

func TestFinish_Success(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	tripRepo := NewMocktripRepository(ctrl)
	txManager := passthroughDo(ctrl)
	metrics := NewMockmetrics(ctrl)

	id := uuid.New()

	active := model.Trip{
		ID:     id,
		Status: model.StatusActive,
		Price:  100,
	}
	completed := model.Trip{
		ID:     id,
		Status: model.StatusCompleted,
		Price:  100,
	}

	tripRepo.EXPECT().GetByID(gomock.Any(), id).Return(active, nil)
	tripRepo.EXPECT().Finish(gomock.Any(), id, gomock.Any()).Return(nil)
	tripRepo.EXPECT().AppendStatusChange(gomock.Any(), gomock.Any()).Return(nil)
	tripRepo.EXPECT().GetByID(gomock.Any(), id).Return(completed, nil)
	metrics.EXPECT().IncCompleted(gomock.Any()).Times(1)

	publisher := &publisherStub{}
	uc := finish.New(tripRepo, txManager, metrics, publisher)

	got, err := uc.Do(context.Background(), id)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Status != model.StatusCompleted {
		t.Errorf("Status = %v, want completed", got.Status)
	}
	if got.ID != id {
		t.Errorf("ID = %v, want %v", got.ID, id)
	}
	if publisher.calls != 1 || publisher.trip.ID != id {
		t.Fatalf("publisher calls = %d, trip = %v", publisher.calls, publisher.trip.ID)
	}
}

func TestFinish_NotFound(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	tripRepo := NewMocktripRepository(ctrl)
	txManager := passthroughDo(ctrl)
	metrics := NewMockmetrics(ctrl)

	id := uuid.New()

	tripRepo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{}, trip.ErrNotFound)

	publisher := &publisherStub{}
	uc := finish.New(tripRepo, txManager, metrics, publisher)

	_, err := uc.Do(context.Background(), id)
	if publisher.calls != 0 {
		t.Fatal("published failed finish")
	}
	if !errors.Is(err, trip.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestFinish_AlreadyDone(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	tripRepo := NewMocktripRepository(ctrl)
	txManager := passthroughDo(ctrl)
	metrics := NewMockmetrics(ctrl)

	id := uuid.New()

	tripRepo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{
		ID:     id,
		Status: model.StatusCompleted,
	}, nil)

	publisher := &publisherStub{}
	uc := finish.New(tripRepo, txManager, metrics, publisher)

	_, err := uc.Do(context.Background(), id)
	if publisher.calls != 0 {
		t.Fatal("published repeated finish")
	}
	if !errors.Is(err, trip.ErrAlreadyDone) {
		t.Errorf("err = %v, want ErrAlreadyDone", err)
	}
}

func TestFinish_EmptyID(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	tripRepo := NewMocktripRepository(ctrl)
	txManager := NewMocktxManager(ctrl)
	metrics := NewMockmetrics(ctrl)

	publisher := &publisherStub{}
	uc := finish.New(tripRepo, txManager, metrics, publisher)

	_, err := uc.Do(context.Background(), uuid.UUID{})

	if publisher.calls != 0 {
		t.Fatal("published invalid finish")
	}
	var ve *trip.ValidationError
	if !errors.As(err, &ve) {
		t.Errorf("err = %v, want ValidationError", err)
	}
}

func TestFinish_PublishFailureDoesNotFailTrip(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	repo := NewMocktripRepository(ctrl)
	tx := passthroughDo(ctrl)
	metrics := NewMockmetrics(ctrl)
	id := uuid.New()
	completed := model.Trip{ID: id, Status: model.StatusCompleted}
	repo.EXPECT().GetByID(gomock.Any(), id).Return(model.Trip{ID: id, Status: model.StatusActive}, nil)
	repo.EXPECT().Finish(gomock.Any(), id, gomock.Any()).Return(nil)
	repo.EXPECT().AppendStatusChange(gomock.Any(), gomock.Any()).Return(nil)
	repo.EXPECT().GetByID(gomock.Any(), id).Return(completed, nil)
	metrics.EXPECT().IncCompleted(gomock.Any())
	publisher := &publisherStub{err: errors.New("broker unavailable")}
	got, err := finish.New(repo, tx, metrics, publisher).Do(context.Background(), id)
	if err != nil || got.ID != id || got.Status != model.StatusCompleted || publisher.calls != 1 {
		t.Fatalf("got = %+v, err = %v, publications = %d", got, err, publisher.calls)
	}
}
