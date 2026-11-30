package positions_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	api "github.com/Kate-Mars/go_labs/internal/generated"
	"github.com/Kate-Mars/go_labs/internal/http/trip/positions"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	saveuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/save"
)

const (
	validPositionBody = `{"coordinates":{"latitude":59.9,"longitude":30.3},"recorded_at":"2026-11-27T12:00:00Z"}`
	maxBodySize       = 1 << 20
)

type fakeUC struct {
	called bool
	input  saveuc.Input
	err    error
}

func (f *fakeUC) Do(ctx context.Context, in saveuc.Input) (model.Position, error) {
	f.called = true
	f.input = in

	if f.err != nil {
		return model.Position{}, f.err
	}

	return model.Position{
		ID:         1,
		TripID:     in.TripID,
		Latitude:   in.Latitude,
		Longitude:  in.Longitude,
		RecordedAt: in.RecordedAt,
	}, nil
}

type fakeCanceller struct {
	called bool
}

func (f *fakeCanceller) Cancel(tripID uuid.UUID) bool {
	f.called = true
	return true
}

func TestSaveHandler_CancelsOnSuccess(t *testing.T) {
	tripID := uuid.New()
	c := &fakeCanceller{}
	uc := &fakeUC{}
	h := positions.NewSaveHandler(slog.Default(), uc, c)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/trips/"+tripID.String()+"/positions",
		bytes.NewBufferString(validPositionBody),
	)

	rec := httptest.NewRecorder()

	h.CreateTripPosition(rec, req, tripID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}

	if !uc.called {
		t.Error("expected usecase to be called")
	}

	if !c.called {
		t.Error("expected Cancel to be called after successful save")
	}
}

func TestSaveHandler_InvalidRequest(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "empty body",
			body: "",
		},
		{
			name: "malformed JSON",
			body: `{"coordinates":`,
		},
		{
			name: "null body",
			body: `null`,
		},
		{
			name: "empty object",
			body: `{}`,
		},
		{
			name: "missing coordinates",
			body: `{"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "null coordinates",
			body: `{"coordinates":null,"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "empty coordinates",
			body: `{"coordinates":{},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "missing latitude",
			body: `{"coordinates":{"longitude":30.3},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "missing longitude",
			body: `{"coordinates":{"latitude":59.9},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "null latitude",
			body: `{"coordinates":{"latitude":null,"longitude":30.3},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "null longitude",
			body: `{"coordinates":{"latitude":59.9,"longitude":null},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "missing recorded_at",
			body: `{"coordinates":{"latitude":59.9,"longitude":30.3}}`,
		},
		{
			name: "null recorded_at",
			body: `{"coordinates":{"latitude":59.9,"longitude":30.3},"recorded_at":null}`,
		},
		{
			name: "invalid recorded_at",
			body: `{"coordinates":{"latitude":59.9,"longitude":30.3},"recorded_at":"invalid"}`,
		},
		{
			name: "invalid latitude type",
			body: `{"coordinates":{"latitude":"59.9","longitude":30.3},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "unknown field",
			body: `{"coordinates":{"latitude":59.9,"longitude":30.3},"recorded_at":"2026-11-27T12:00:00Z","extra":true}`,
		},
		{
			name: "unknown coordinate field",
			body: `{"coordinates":{"latitude":59.9,"longitude":30.3,"extra":true},"recorded_at":"2026-11-27T12:00:00Z"}`,
		},
		{
			name: "trailing JSON",
			body: validPositionBody + `{}`,
		},
		{
			name: "trailing null",
			body: validPositionBody + `null`,
		},
		{
			name: "oversized body",
			body: validPositionBody + strings.Repeat(" ", maxBodySize),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tripID := uuid.New()
			uc := &fakeUC{}
			c := &fakeCanceller{}

			h := positions.NewSaveHandler(slog.Default(), uc, c)

			req := httptest.NewRequest(
				http.MethodPost,
				"/api/v1/trips/"+tripID.String()+"/positions",
				strings.NewReader(tt.body),
			)

			rec := httptest.NewRecorder()

			h.CreateTripPosition(rec, req, tripID)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
			}

			var problem api.Problem

			if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
				t.Fatalf("decode problem: %v", err)
			}

			if problem.Code != "invalid_request" {
				t.Errorf("code = %q, want invalid_request", problem.Code)
			}

			if uc.called {
				t.Error("usecase must not be called for invalid request")
			}

			if c.called {
				t.Error("Cancel must not be called for invalid request")
			}
		})
	}
}

func TestSaveHandler_AcceptsZeroCoordinates(t *testing.T) {
	tripID := uuid.New()
	uc := &fakeUC{}
	c := &fakeCanceller{}

	h := positions.NewSaveHandler(slog.Default(), uc, c)

	body := `{"coordinates":{"latitude":0,"longitude":0},"recorded_at":"2026-11-27T12:00:00Z"}`

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/trips/"+tripID.String()+"/positions",
		strings.NewReader(body),
	)

	rec := httptest.NewRecorder()

	h.CreateTripPosition(rec, req, tripID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}

	if !uc.called {
		t.Fatal("expected usecase to be called")
	}

	if uc.input.Latitude != 0 || uc.input.Longitude != 0 {
		t.Error("expected zero coordinates")
	}

	if !c.called {
		t.Error("expected Cancel to be called")
	}
}

func TestSaveHandler_DoesNotCancelOnError(t *testing.T) {
	tripID := uuid.New()

	uc := &fakeUC{
		err: errors.New("save failed"),
	}

	c := &fakeCanceller{}

	h := positions.NewSaveHandler(slog.Default(), uc, c)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/trips/"+tripID.String()+"/positions",
		strings.NewReader(validPositionBody),
	)

	rec := httptest.NewRecorder()

	h.CreateTripPosition(rec, req, tripID)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500, body = %s", rec.Code, rec.Body.String())
	}

	if !uc.called {
		t.Error("expected usecase to be called")
	}

	if c.called {
		t.Error("Cancel must not be called after failed save")
	}
}
