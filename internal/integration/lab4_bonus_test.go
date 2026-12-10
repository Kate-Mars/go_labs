//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/Kate-Mars/go_labs/internal/generated/trip/v1"
)

func bonusClient(t *testing.T) pb.TripServiceClient {
	t.Helper()
	if os.Getenv("LAB4_E2E") != "1" {
		t.Skip("set LAB4_E2E=1 and start trip-service")
	}
	conn, err := grpc.NewClient(envOr("LAB4_GRPC_TARGET", "localhost:9091"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return pb.NewTripServiceClient(conn)
}

func bonusTrip(t *testing.T, ctx context.Context, c pb.TripServiceClient) *pb.Trip {
	t.Helper()
	tr, err := c.CreateTrip(ctx, &pb.CreateTripRequest{UserId: uuid.NewString(), DriverId: uuid.NewString(), StartPoint: &pb.Coordinates{Latitude: 59.9, Longitude: 30.3}, EndPoint: &pb.Coordinates{Latitude: 59.91, Longitude: 30.31}, Price: 1450})
	require.NoError(t, err)
	return tr
}

func TestLab4WatchEndToEnd(t *testing.T) {
	c := bonusClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tr := bonusTrip(t, ctx, c)
	streams := make([]pb.TripService_WatchTripPositionsClient, 0, 2)
	for i := 0; i < 2; i++ {
		stream, err := c.WatchTripPositions(ctx, &pb.WatchTripPositionsRequest{TripId: tr.GetId()})
		require.NoError(t, err)
		md, err := stream.Header()
		require.NoError(t, err)
		require.Equal(t, []string{"true"}, md.Get("watch-ready"))
		streams = append(streams, stream)
	}
	saved, err := c.AddPosition(ctx, &pb.AddPositionRequest{TripId: tr.GetId(), Coordinates: &pb.Coordinates{Latitude: 59.91, Longitude: 30.31}, RecordedAt: timestamppb.Now()})
	require.NoError(t, err)
	// The second point goes through HTTP: both transports share the observer.
	raw, err := json.Marshal(map[string]any{"coordinates": map[string]float64{fieldLatitude: 59.92, fieldLongitude: 30.32}, "recorded_at": time.Now().UTC()})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, envOr("LAB4_HTTP_URL", "http://localhost:8080")+"/api/v1/trips/"+tr.GetId()+"/positions", bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	for _, s := range streams {
		p, err := s.Recv()
		require.NoError(t, err)
		require.Equal(t, saved.GetId(), p.GetId())
		p, err = s.Recv()
		require.NoError(t, err)
		require.Equal(t, 59.92, p.GetCoordinates().GetLatitude())
	}
	_, err = c.FinishTrip(ctx, &pb.FinishTripRequest{TripId: tr.GetId()})
	require.NoError(t, err)
	for _, s := range streams {
		_, err := s.Recv()
		require.ErrorIs(t, err, io.EOF)
	}
	t.Logf("both subscribers received gRPC position %d and HTTP position, closed after finish: trip_id=%s", saved.GetId(), tr.GetId())
}

// Simulates the external participant: read a real completed event, then send
// a new CreateTrip command carrying its W3C context. No production loopback.
func TestLab4TraceBridge(t *testing.T) {
	c := bonusClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tr := bonusTrip(t, ctx, c)
	brokers := strings.Split(os.Getenv(brokerEnv), ",")
	require.NotEmpty(t, os.Getenv(brokerEnv))
	events := envOr("TRIP_EVENTS_TOPIC", "trip.events.v1")
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(events), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	require.NoError(t, err)
	defer client.Close()
	// Send a sampled parent to gRPC, so sampling is deterministic with a parent-based sampler.
	traceID := strings.ReplaceAll(uuid.NewString(), "-", "")
	parentID := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	finishCtx := metadata.AppendToOutgoingContext(ctx, "traceparent", "00-"+traceID+"-"+parentID+"-01")
	_, err = c.FinishTrip(finishCtx, &pb.FinishTripRequest{TripId: tr.GetId()})
	require.NoError(t, err)
	carrier := readEventContext(t, ctx, client, tr.GetId())
	sc := trace.SpanContextFromContext(propagation.TraceContext{}.Extract(ctx, carrier))
	require.True(t, sc.IsValid())
	require.Equal(t, traceID, sc.TraceID().String())
	commandID, driverID := uuid.New(), uuid.New()
	body, err := json.Marshal(map[string]any{"command_id": commandID, "driver_id": driverID, "user_id": uuid.New(), "start_point": map[string]float64{fieldLatitude: 59.9, fieldLongitude: 30.3}, "end_point": map[string]float64{fieldLatitude: 59.91, fieldLongitude: 30.31}, "price": 1450, "issued_at": time.Now().UTC()})
	require.NoError(t, err)
	headers := make([]kgo.RecordHeader, 0, len(carrier)+1)
	headers = append(headers, kgo.RecordHeader{Key: "content-type", Value: []byte("application/json")})
	for k, v := range carrier {
		headers = append(headers, kgo.RecordHeader{Key: k, Value: []byte(v)})
	}
	command := &kgo.Record{Topic: envOr("TRIP_COMMANDS_TOPIC", "trip.commands.v1"), Key: []byte(driverID.String()), Value: body, Headers: headers}
	require.NoError(t, client.ProduceSync(ctx, command).FirstErr())
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	require.NoError(t, err)
	defer pool.Close()
	var created uuid.UUID
	require.Eventually(t, func() bool {
		pollCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		return pool.QueryRow(pollCtx, `SELECT trip_id FROM processed_commands WHERE command_id=$1`, commandID).Scan(&created) == nil
	}, 30*time.Second, 500*time.Millisecond)
	t.Logf("trace_id=%s publish_span_id=%s original_trip=%s command_id=%s created_trip=%s", traceID, sc.SpanID(), tr.GetId(), commandID, created)
	// Jaeger must still be inspected to confirm consume has the publish parent.
}

func readEventContext(t *testing.T, ctx context.Context, client *kgo.Client, tripID string) propagation.MapCarrier {
	t.Helper()
	for ctx.Err() == nil {
		fetches := client.PollRecords(ctx, 100)
		for _, r := range fetches.Records() {
			if string(r.Key) != tripID {
				continue
			}
			carrier := propagation.MapCarrier{}
			for _, h := range r.Headers {
				if h.Key == "traceparent" || h.Key == "tracestate" {
					carrier.Set(h.Key, string(h.Value))
				}
			}
			require.NotEmpty(t, carrier.Get("traceparent"))
			return carrier
		}
	}
	t.Fatal("completed event not found")
	return nil
}
