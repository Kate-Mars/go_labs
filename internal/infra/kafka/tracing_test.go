package kafka

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestPublisherInjectsTrace(t *testing.T) {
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
	ctx, parent := provider.Tracer("test").Start(context.Background(), "finish")
	client := &producerStub{}
	publisher, err := NewCompletedPublisher(client, eventsTopic, slog.Default())
	require.NoError(t, err)
	require.NoError(t, publisher.PublishCompleted(ctx, completedTrip()))
	parent.End()
	carrier := propagation.MapCarrier{}
	for _, header := range client.record.Headers {
		carrier.Set(header.Key, string(header.Value))
	}
	extracted := trace.SpanContextFromContext(otel.GetTextMapPropagator().Extract(context.Background(), carrier))
	require.True(t, extracted.IsValid())
	require.Equal(t, parent.SpanContext().TraceID(), extracted.TraceID())
	spans := recorder.Ended()
	require.Len(t, spans, 2)
	require.Equal(t, trace.SpanKindProducer, spans[0].SpanKind())
	require.Equal(t, spans[0].SpanContext().SpanID(), extracted.SpanID())
	require.Equal(t, parent.SpanContext().SpanID(), spans[0].Parent().SpanID())
}
