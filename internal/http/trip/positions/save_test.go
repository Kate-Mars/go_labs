package positions_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	api "github.com/Kate-Mars/go_labs/internal/generated"
	"github.com/Kate-Mars/go_labs/internal/http/trip/positions"
	model "github.com/Kate-Mars/go_labs/internal/model/trip"
	saveuc "github.com/Kate-Mars/go_labs/internal/usecase/trip/positions/save"
)

const (
	validPositionBody = `{"coordinates":{"latitude":59.9,"longitude":30.3},"recorded_at":"2026-11-27T12:00:00Z"}`
	maxBodySize       = 1 << 20
)

func positionInput(tripID uuid.UUID, latitude, longitude float64) saveuc.Input {
	return saveuc.Input{
		TripID:     tripID,
		Latitude:   latitude,
		Longitude:  longitude,
		RecordedAt: time.Date(2026, time.November, 27, 12, 0, 0, 0, time.UTC),
	}
}

func savedPosition(in saveuc.Input) model.Position {
	return model.Position{
		ID:         1,
		TripID:     in.TripID,
		Latitude:   in.Latitude,
		Longitude:  in.Longitude,
		RecordedAt: in.RecordedAt,
	}
}

func TestSaveHandler_CancelsOnSuccess(t *testing.T) {
	tripID := uuid.New()
	ctrl := gomock.NewController(t)
	uc := NewMocksaveUsecase(ctrl)
	c := NewMockpositionCanceller(ctrl)
	in := positionInput(tripID, 59.9, 30.3)
	gomock.InOrder(
		uc.EXPECT().Do(gomock.Any(), in).Return(savedPosition(in), nil),
		c.EXPECT().Cancel(tripID).Return(true),
	)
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
			ctrl := gomock.NewController(t)
			uc := NewMocksaveUsecase(ctrl)
			c := NewMockpositionCanceller(ctrl)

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
		})
	}
}

func TestSaveHandler_AcceptsZeroCoordinates(t *testing.T) {
	tripID := uuid.New()
	ctrl := gomock.NewController(t)
	uc := NewMocksaveUsecase(ctrl)
	c := NewMockpositionCanceller(ctrl)
	in := positionInput(tripID, 0, 0)
	gomock.InOrder(
		uc.EXPECT().Do(gomock.Any(), in).Return(savedPosition(in), nil),
		c.EXPECT().Cancel(tripID).Return(true),
	)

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
}

func TestSaveHandler_DoesNotCancelOnError(t *testing.T) {
	tripID := uuid.New()

	ctrl := gomock.NewController(t)
	uc := NewMocksaveUsecase(ctrl)
	c := NewMockpositionCanceller(ctrl)
	in := positionInput(tripID, 59.9, 30.3)
	uc.EXPECT().Do(gomock.Any(), in).Return(model.Position{}, errors.New("save failed"))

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
}
