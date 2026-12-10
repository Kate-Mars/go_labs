package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kate-Mars/go_labs/internal/domain/trip"
	"github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
)

const (
	resultSuccess     = "ok"
	resultDuplicate   = "duplicate"
	resultDLQ         = "dlq"
	processingTimeout = 5 * time.Second
)

type creator interface {
	Do(context.Context, uuid.UUID, create.Input) (bool, error)
}
type producer interface {
	ProduceSync(context.Context, ...*kgo.Record) kgo.ProduceResults
}

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}
type command struct {
	CommandID uuid.UUID `json:"command_id"`
	UserID    uuid.UUID `json:"user_id"`
	DriverID  uuid.UUID `json:"driver_id"`
	Start     *point    `json:"start_point"`
	End       *point    `json:"end_point"`
	Price     *int64    `json:"price"`
	IssuedAt  time.Time `json:"issued_at"`
}

func decode(body []byte) (command, create.Input, error) {
	var c command
	if err := json.Unmarshal(body, &c); err != nil {
		return c, create.Input{}, fmt.Errorf("decode command: %w", err)
	}
	if c.CommandID == uuid.Nil || c.UserID == uuid.Nil || c.DriverID == uuid.Nil || c.IssuedAt.IsZero() || c.Price == nil || !validPoint(c.Start) || !validPoint(c.End) {
		return c, create.Input{}, fmt.Errorf("required command fields missing or null")
	}
	return c, create.Input{UserID: c.UserID, DriverID: c.DriverID, StartLatitude: *c.Start.Latitude, StartLongitude: *c.Start.Longitude, EndLatitude: *c.End.Latitude, EndLongitude: *c.End.Longitude, Price: *c.Price}, nil
}
func validPoint(p *point) bool { return p != nil && p.Latitude != nil && p.Longitude != nil }

type Handler struct {
	creator         creator
	producer        producer
	dlqTopic        string
	log             *slog.Logger
	consumed        metric.Int64Counter
	publishDuration metric.Float64Histogram
}

func NewHandler(c creator, p producer, dlqTopic string, log *slog.Logger) (*Handler, error) {
	counter, err := otel.Meter("trip-service/kafka").Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, fmt.Errorf("create consumed metric: %w", err)
	}
	duration, err := otel.Meter("trip-service/kafka").Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create publish duration metric: %w", err)
	}
	return &Handler{publishDuration: duration, creator: c, producer: p, dlqTopic: dlqTopic, log: log, consumed: counter}, nil
}

// Handle returns nil only when the trip, duplicate or DLQ delivery is confirmed.
func (h *Handler) Handle(ctx context.Context, r *kgo.Record) error {
	carrier := propagation.MapCarrier{}
	for _, header := range r.Headers {
		carrier.Set(header.Key, string(header.Value))
	}
	ctx = otel.GetTextMapPropagator().Extract(ctx, carrier)
	ctx, span := otel.Tracer("trip-service/kafka").Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attribute.String("messaging.destination.name", r.Topic)))
	defer span.End()
	workCtx, cancel := context.WithTimeout(ctx, processingTimeout)
	result, reason, err := h.process(workCtx, r)
	cancel()
	if err != nil {
		span.RecordError(err)
		if dlqErr := h.sendDLQ(ctx, r, reason, err); dlqErr != nil {
			return dlqErr
		}
	}
	h.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func (h *Handler) process(ctx context.Context, r *kgo.Record) (string, string, error) {
	c, in, err := decode(r.Value)
	if err != nil {
		return resultDLQ, "invalid_command", err
	}
	if string(r.Key) != c.DriverID.String() {
		return resultDLQ, "invalid_key", fmt.Errorf("command key must equal driver_id")
	}
	created, err := h.creator.Do(ctx, c.CommandID, in)
	if err != nil {
		reason := "processing_error"
		var validation *trip.ValidationError
		switch {
		case errors.As(err, &validation):
			reason = "validation_error"
		case errors.Is(err, trip.ErrDriverBusy):
			reason = "driver_busy"
		}
		return resultDLQ, reason, err
	}
	if !created {
		return resultDuplicate, "", nil
	}
	return resultSuccess, "", nil
}
