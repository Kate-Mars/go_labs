package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	model "github.com/Kate-Mars/go_labs/internal/model/trip"
)

const (
	completedEventType = "trip.completed"
	publishTimeout     = 3 * time.Second
)

type recordProducer interface {
	ProduceSync(context.Context, ...*kgo.Record) kgo.ProduceResults
}

type completedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type CompletedPublisher struct {
	client    recordProducer
	topic     string
	log       *slog.Logger
	published metric.Int64Counter
	duration  metric.Float64Histogram
}

func NewCompletedPublisher(client recordProducer, topic string, log *slog.Logger) (*CompletedPublisher, error) {
	counter, err := otel.Meter("trip-service/kafka").Int64Counter("tripgo.events.published", metric.WithDescription("Trip events published by result"))
	if err != nil {
		return nil, fmt.Errorf("create published events metric: %w", err)
	}
	duration, err := otel.Meter("trip-service/kafka").Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create publish duration metric: %w", err)
	}
	return &CompletedPublisher{duration: duration, client: client, topic: topic, log: log, published: counter}, nil
}

func (p *CompletedPublisher) PublishCompleted(ctx context.Context, t model.Trip) error {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	ctx, span := otel.Tracer("trip-service/kafka").Start(ctx, "publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.system", "kafka"), attribute.String("messaging.destination.name", p.topic)))
	defer span.End()
	record, err := completedRecord(p.topic, t)
	if err == nil {
		carrier := propagation.MapCarrier{}
		otel.GetTextMapPropagator().Inject(ctx, carrier)
		for key, value := range carrier {
			record.Headers = append(record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
		}
		started := time.Now()
		err = p.client.ProduceSync(ctx, record).FirstErr()
		p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", p.topic)))
	}
	result := "ok"
	if err != nil {
		result = "error"
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, err.Error())
		p.log.ErrorContext(ctx, "publish trip completed event failed", "trip_id", t.ID, "topic", p.topic, "err", err)
	}
	p.published.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result), attribute.String("event_type", completedEventType)))
	return err
}

func completedRecord(topic string, t model.Trip) (*kgo.Record, error) {
	if t.FinishedAt == nil {
		return nil, fmt.Errorf("completed trip %s has no finished_at", t.ID)
	}
	event := completedEvent{
		EventID: uuid.New(), EventType: completedEventType,
		TripID: t.ID, UserID: t.UserID, DriverID: t.DriverID, Price: t.Price,
		StartedAt: t.StartedAt.UTC(), FinishedAt: t.FinishedAt.UTC(), OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("encode completed event: %w", err)
	}
	return &kgo.Record{
		Topic: topic, Key: []byte(t.ID.String()), Value: body,
		Headers: []kgo.RecordHeader{
			{Key: "event_type", Value: []byte(event.EventType)},
			{Key: "event_id", Value: []byte(event.EventID.String())},
			{Key: "content-type", Value: []byte("application/json")},
		},
	}, nil
}
