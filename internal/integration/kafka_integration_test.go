//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

// Runs against the real lab environment with make run in another terminal.
const brokerEnv = "BROKER_BROKERS"

func TestKafkaCommandEndToEnd(t *testing.T) {
	if os.Getenv("LAB4_E2E") != "1" {
		t.Skip("set LAB4_E2E=1 and start trip-service")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	require.NotEmpty(t, os.Getenv("DATABASE_URL"))
	require.NotEmpty(t, os.Getenv(brokerEnv))
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	require.NoError(t, err)
	defer pool.Close()
	client, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(os.Getenv(brokerEnv), ",")...))
	require.NoError(t, err)
	defer client.Close()
	topic := envOr("TRIP_COMMANDS_TOPIC", "trip.commands.v1")
	group := envOr("CONSUMER_GROUP", "trip-service")
	commandID, driverID := uuid.New(), uuid.New()
	body, err := json.Marshal(map[string]any{"command_id": commandID, "driver_id": driverID, "user_id": uuid.New(), "start_point": map[string]float64{fieldLatitude: 59.9398, fieldLongitude: 30.3146}, "end_point": map[string]float64{fieldLatitude: 59.929, fieldLongitude: 30.3626}, "price": 1450, "issued_at": time.Now().UTC()})
	require.NoError(t, err)
	send := func(value []byte) *kgo.Record {
		r := &kgo.Record{Topic: topic, Key: []byte(driverID.String()), Value: value, Headers: []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}}}
		require.NoError(t, client.ProduceSync(ctx, r).FirstErr())
		return r
	}
	// The invalid message precedes a valid one with the same partition key.
	send([]byte(`{"invalid":true}`))
	send(body)
	last := send(body)
	admin := kadm.NewClient(client)
	require.Eventually(t, func() bool {
		pollCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		offsets, err := admin.FetchOffsets(pollCtx, group)
		if err != nil {
			return false
		}
		off, ok := offsets.Lookup(topic, last.Partition)
		return ok && off.Err == nil && off.At > last.Offset
	}, 35*time.Second, 500*time.Millisecond, "consumer did not commit the duplicate")
	var count int
	var tripID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `SELECT trip_id FROM processed_commands WHERE command_id=$1`, commandID).Scan(&tripID))
	require.NotEqual(t, uuid.Nil, tripID)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM trips WHERE driver_id=$1`, driverID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM trips WHERE id=$1 AND driver_id=$2`, tripID, driverID).Scan(&count))
	require.Equal(t, 1, count)
	verifyDLQ(t, ctx, strings.Split(os.Getenv(brokerEnv), ","), envOr("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq"), driverID.String())
	// Keep the test trip for manual inspection; unique IDs isolate repeated runs.
	t.Logf("command_id=%s trip_id=%s partition=%d committed beyond offset=%d", commandID, tripID, last.Partition, last.Offset)
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func verifyDLQ(t *testing.T, ctx context.Context, brokers []string, topic, key string) {
	t.Helper()
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	require.NoError(t, err)
	defer client.Close()
	for ctx.Err() == nil {
		fetches := client.PollRecords(ctx, 100)
		for _, r := range fetches.Records() {
			if string(r.Key) != key || string(r.Value) != `{"invalid":true}` {
				continue
			}
			headers := make(map[string]string, len(r.Headers))
			for _, h := range r.Headers {
				headers[h.Key] = string(h.Value)
			}
			for _, h := range []string{"dlq.reason", "dlq.error", "dlq.original_topic", "dlq.original_partition", "dlq.original_offset", "dlq.occurred_at"} {
				require.NotEmpty(t, headers[h])
			}
			return
		}
	}
	t.Fatal("invalid command not found in DLQ")
}

const (
	fieldLatitude  = "latitude"
	fieldLongitude = "longitude"
)
