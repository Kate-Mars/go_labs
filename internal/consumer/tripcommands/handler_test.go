package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
)

const (
	commandsTopic = "trip.commands.v1"
	dlqTopic      = "trip.commands.v1.dlq"
)

type creatorStub struct {
	seen  map[uuid.UUID]bool
	calls int
}

func (s *creatorStub) Do(_ context.Context, id uuid.UUID, _ create.Input) (bool, error) {
	s.calls++
	if s.seen[id] {
		return false, nil
	}
	s.seen[id] = true
	return true, nil
}

type dlqStub struct {
	record *kgo.Record
	err    error
}

func (s *dlqStub) ProduceSync(_ context.Context, records ...*kgo.Record) kgo.ProduceResults {
	s.record = records[0]
	return kgo.ProduceResults{{Record: s.record, Err: s.err}}
}

func validRecord(t *testing.T) *kgo.Record {
	t.Helper()
	lat, lng, price := 59.9, 30.3, int64(100)
	c := command{CommandID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Start: &point{Latitude: &lat, Longitude: &lng}, End: &point{Latitude: &lat, Longitude: &lng}, Price: &price, IssuedAt: time.Now().UTC()}
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return &kgo.Record{Topic: commandsTopic, Key: []byte(c.DriverID.String()), Value: body, Partition: 2, Offset: 15}
}

func TestHandleValidDuplicateAndInvalid(t *testing.T) {
	t.Parallel()
	c := &creatorStub{seen: make(map[uuid.UUID]bool)}
	p := &dlqStub{}
	h, err := NewHandler(c, p, dlqTopic, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r := validRecord(t)
	for i := 0; i < 2; i++ {
		if err := h.Handle(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.seen) != 1 || p.record != nil {
		t.Fatal("duplicate created another trip or was sent to DLQ")
	}
	invalid := &kgo.Record{Topic: commandsTopic, Key: r.Key, Value: []byte("{bad"), Partition: 2, Offset: 16}
	if err := h.Handle(ctx, invalid); err != nil {
		t.Fatal(err)
	}
	if p.record == nil || p.record.Topic != dlqTopic || string(p.record.Value) != string(invalid.Value) || string(p.record.Key) != string(invalid.Key) {
		t.Fatalf("unexpected DLQ record: %+v", p.record)
	}
	headers := make(map[string]string, len(p.record.Headers))
	for _, header := range p.record.Headers {
		headers[header.Key] = string(header.Value)
	}
	for _, key := range []string{"dlq.reason", "dlq.error", "dlq.original_topic", "dlq.original_partition", "dlq.original_offset", "dlq.occurred_at"} {
		if headers[key] == "" {
			t.Fatalf("missing %s", key)
		}
	}
	if headers["dlq.original_offset"] != "16" || headers["dlq.original_partition"] != "2" {
		t.Fatal(headers)
	}
	if err := h.Handle(ctx, validRecord(t)); err != nil {
		t.Fatal(err)
	}
	if len(c.seen) != 2 || c.calls != 3 {
		t.Fatal("invalid message blocked subsequent command")
	}
}

func TestPartitionDoesNotSkipFailedDLQ(t *testing.T) {
	t.Parallel()
	c := &creatorStub{seen: make(map[uuid.UUID]bool)}
	brokerErr := errors.New("broker unavailable")
	h, err := NewHandler(c, &dlqStub{err: brokerErr}, dlqTopic, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	consumer := &Consumer{handler: h, log: slog.Default()}
	first := validRecord(t)
	invalid := &kgo.Record{Topic: commandsTopic, Value: []byte("null")}
	result := consumer.processPartition(context.Background(), []*kgo.Record{first, invalid, validRecord(t)})
	if result.last != first || result.retry != invalid || c.calls != 1 {
		t.Fatal("offset would skip undelivered DLQ")
	}
}
