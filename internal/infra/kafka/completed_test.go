package kafka

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const eventsTopic = "trip.events.v1"

type producerStub struct {
	record *kgo.Record
	err    error
}

func (s *producerStub) ProduceSync(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
	s.record = records[0]
	return kgo.ProduceResults{{Record: s.record, Err: s.err}}
}

func completedTrip() model.Trip {
	start := time.Date(2026, 8, 24, 12, 0, 0, 0, time.FixedZone("test", 3600))
	finish := start.Add(18 * time.Minute)
	return model.Trip{ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 1450, Status: model.StatusCompleted, StartedAt: start, FinishedAt: &finish}
}

func TestPublishCompleted(t *testing.T) {
	t.Parallel()
	client := &producerStub{}
	p, err := NewCompletedPublisher(client, eventsTopic, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	trip := completedTrip()
	if err := p.PublishCompleted(context.Background(), trip); err != nil {
		t.Fatal(err)
	}
	rec := client.record
	if rec == nil || rec.Topic != eventsTopic || string(rec.Key) != trip.ID.String() {
		t.Fatalf("unexpected record: %+v", rec)
	}
	var event completedEvent
	if err := json.Unmarshal(rec.Value, &event); err != nil {
		t.Fatal(err)
	}
	if event.EventID == uuid.Nil || event.EventType != completedEventType || event.TripID != trip.ID || event.UserID != trip.UserID || event.DriverID != trip.DriverID || event.Price != trip.Price {
		t.Fatalf("unexpected event: %+v", event)
	}
	if !event.StartedAt.Equal(trip.StartedAt) || !event.FinishedAt.Equal(*trip.FinishedAt) || event.OccurredAt.IsZero() || event.StartedAt.Location() != time.UTC || event.FinishedAt.Location() != time.UTC {
		t.Fatalf("unexpected timestamps: %+v", event)
	}
	headers := make(map[string]string, len(rec.Headers))
	for _, h := range rec.Headers {
		headers[h.Key] = string(h.Value)
	}
	if headers["event_id"] != event.EventID.String() || headers["event_type"] != completedEventType || headers["content-type"] != "application/json" {
		t.Fatalf("unexpected headers: %+v", headers)
	}
}

func TestPublishCompletedBrokerError(t *testing.T) {
	t.Parallel()
	brokerErr := errors.New("broker unavailable")
	client := &producerStub{err: brokerErr}
	var output bytes.Buffer
	p, err := NewCompletedPublisher(client, eventsTopic, slog.New(slog.NewJSONHandler(&output, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.PublishCompleted(context.Background(), completedTrip()); !errors.Is(err, brokerErr) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(output.String(), `"level":"ERROR"`) || !strings.Contains(output.String(), brokerErr.Error()) {
		t.Fatalf("missing error log: %s", output.String())
	}
}
