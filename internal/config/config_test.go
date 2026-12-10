package config_test

import (
	"slices"
	"testing"

	"github.com/Kate-Mars/go_labs/internal/config"
)

const testBroker = "localhost:19092"

const testDBURL = "postgres://user:pass@localhost:5432/db" //nolint:gosec

func setEnv(t *testing.T, key, value string) {
	t.Helper()
	t.Setenv(key, value)
}

func TestLoad_Success(t *testing.T) {
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	setEnv(t, "HTTP_ADDR", ":8080")
	setEnv(t, "DATABASE_URL", testDBURL)
	setEnv(t, "LOG_LEVEL", "debug")
	setEnv(t, "SHUTDOWN_TIMEOUT", "5s")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.DatabaseURL != testDBURL {
		t.Errorf("DatabaseURL = %q, want %q", cfg.DatabaseURL, testDBURL)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug", cfg.LogLevel)
	}
}

func TestLoad_MissingHTTPAddr(t *testing.T) {
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	setEnv(t, "HTTP_ADDR", "")
	setEnv(t, "DATABASE_URL", testDBURL)

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_MissingDatabaseURL(t *testing.T) {
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	setEnv(t, "HTTP_ADDR", ":8080")
	setEnv(t, "DATABASE_URL", "")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_InvalidShutdownTimeout(t *testing.T) {
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	setEnv(t, "HTTP_ADDR", ":8080")
	setEnv(t, "DATABASE_URL", testDBURL)
	setEnv(t, "SHUTDOWN_TIMEOUT", "abc")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_InvalidMaxConns(t *testing.T) {
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	setEnv(t, "HTTP_ADDR", ":8080")
	setEnv(t, "DATABASE_URL", testDBURL)
	setEnv(t, "DATABASE_MAX_CONNS", "-1")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_MinGreaterThanMax(t *testing.T) {
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	setEnv(t, "HTTP_ADDR", ":8080")
	setEnv(t, "DATABASE_URL", testDBURL)
	setEnv(t, "DATABASE_MAX_CONNS", "2")
	setEnv(t, "DATABASE_MIN_CONNS", "5")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestLoad_PositionScanBatchSize(t *testing.T) {
	t.Setenv("HTTP_ADDR", ":8080")
	t.Setenv("DATABASE_URL", testDBURL)
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	for _, tc := range []struct {
		value string
		want  int32
	}{{"", 100}, {"250", 250}, {"0", 0}, {"-1", 0}, {"abc", 0}} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("POSITION_SCAN_BATCH_SIZE", tc.value)
			cfg, err := config.Load()
			if tc.want == 0 {
				if err == nil {
					t.Fatal("expected invalid batch size error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.PositionScanBatchSize != tc.want {
				t.Fatalf("batch size = %d, want %d", cfg.PositionScanBatchSize, tc.want)
			}
		})
	}
}

func TestLoad_GRPCAddr(t *testing.T) {
	t.Setenv("HTTP_ADDR", ":8080")
	t.Setenv("DATABASE_URL", testDBURL)
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	for _, tc := range []struct {
		value string
		want  string
	}{{"", ":9091"}, {"127.0.0.1:19091", "127.0.0.1:19091"}} {
		t.Run(tc.want, func(t *testing.T) {
			t.Setenv("GRPC_ADDR", tc.value)
			cfg, err := config.Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.GRPCAddr != tc.want {
				t.Errorf("GRPCAddr = %q, want %q", cfg.GRPCAddr, tc.want)
			}
		})
	}
}

func TestLoad_PushGRPCAddr(t *testing.T) {
	t.Setenv("HTTP_ADDR", ":8080")
	t.Setenv("DATABASE_URL", testDBURL)
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", testBroker)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PushGRPCAddr != "localhost:9095" {
		t.Fatalf("unexpected push address: %s", cfg.PushGRPCAddr)
	}
	t.Setenv("PUSH_GRPC_ADDR", "")
	if _, err := config.Load(); err == nil {
		t.Fatal("expected missing PUSH_GRPC_ADDR error")
	}
}

func TestLoad_Broker(t *testing.T) {
	t.Setenv("HTTP_ADDR", ":8080")
	t.Setenv("DATABASE_URL", testDBURL)
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("TRIP_EVENTS_TOPIC", "")
	t.Setenv("TRIP_COMMANDS_TOPIC", "")
	t.Setenv("TRIP_COMMANDS_DLQ_TOPIC", "")
	t.Setenv("CONSUMER_GROUP", "")

	for _, tc := range []struct {
		name  string
		value string
		want  []string
	}{
		{name: "single", value: testBroker, want: []string{testBroker}},
		{name: "multiple", value: testBroker + ", localhost:29092 ", want: []string{testBroker, "localhost:29092"}},
		{name: "missing"},
		{name: "empty entry", value: testBroker + ","},
		{name: "spaces", value: "   "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BROKER_BROKERS", tc.value)
			cfg, err := config.Load()
			if tc.want == nil {
				if err == nil {
					t.Fatal("expected invalid broker configuration")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.BrokerBrokers, tc.want) {
				t.Fatalf("brokers = %v, want %v", cfg.BrokerBrokers, tc.want)
			}
			if cfg.TripEventsTopic != "trip.events.v1" || cfg.TripCommandsTopic != "trip.commands.v1" ||
				cfg.TripCommandsDLQTopic != "trip.commands.v1.dlq" || cfg.ConsumerGroup != "trip-service" {
				t.Fatalf("unexpected Kafka defaults: %v %v %v %v", cfg.TripEventsTopic, cfg.TripCommandsTopic, cfg.TripCommandsDLQTopic, cfg.ConsumerGroup)
			}
		})
	}
}
