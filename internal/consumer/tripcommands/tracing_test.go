package tripcommands

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kate-Mars/go_labs/internal/usecase/trip/create"
)

type tracingCreator struct{ span trace.SpanContext }

func (c *tracingCreator) Do(ctx context.Context, _ uuid.UUID, _ create.Input) (bool, error) {
	c.span = trace.SpanContextFromContext(ctx)
	return true, nil
}

func TestConsumerContinuesTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	oldProvider, oldPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(oldProvider)
		otel.SetTextMapPropagator(oldPropagator)
		require.NoError(t, provider.Shutdown(context.Background()))
	})
	ctx, parent := provider.Tracer("test").Start(context.Background(), "publish", trace.WithSpanKind(trace.SpanKindProducer))
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	parent.End()
	r := validRecord(t)
	r.Headers = append(r.Headers, kgo.RecordHeader{Key: "traceparent", Value: []byte(carrier.Get("traceparent"))})
	creator := &tracingCreator{}
	h, err := NewHandler(creator, &dlqStub{}, dlqTopic, slog.Default())
	require.NoError(t, err)
	require.NoError(t, h.Handle(context.Background(), r))
	require.Equal(t, parent.SpanContext().TraceID(), creator.span.TraceID())
	spans := recorder.Ended()
	require.Len(t, spans, 2)
	require.Equal(t, parent.SpanContext().SpanID(), spans[1].Parent().SpanID())
	require.Equal(t, trace.SpanKindConsumer, spans[1].SpanKind())
}
