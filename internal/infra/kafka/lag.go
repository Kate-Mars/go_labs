package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// RegisterLag measures broker-side committed offsets, not just locally fetched records.
func RegisterLag(client *kgo.Client, group, topic string, log *slog.Logger) (metric.Registration, error) {
	meter := otel.Meter("trip-service/kafka")
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithDescription("Consumer group lag in records"))
	if err != nil {
		return nil, fmt.Errorf("create lag metric: %w", err)
	}
	admin := kadm.NewClient(client)
	return meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		groups, err := admin.Lag(ctx, group)
		if err != nil {
			log.WarnContext(ctx, "read Kafka group lag failed", "err", err)
			return nil
		}
		g, ok := groups[group]
		if !ok {
			return nil
		}
		if err := g.Error(); err != nil {
			log.WarnContext(ctx, "Kafka group lag unavailable", "err", err)
			return nil
		}
		partitions := g.Lag[topic]
		if len(partitions) == 0 {
			return nil
		}
		var total int64
		for _, lag := range partitions {
			if lag.Err != nil || lag.Lag < 0 {
				return nil
			}
			total += lag.Lag
		}
		observer.ObserveInt64(gauge, total)
		return nil
	}, gauge)
}
