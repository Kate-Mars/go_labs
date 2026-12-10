package kafka_test

import (
	"testing"

	"github.com/Kate-Mars/go_labs/internal/infra/kafka"
)

func TestNewProducer(t *testing.T) {
	client, err := kafka.NewProducer([]string{"localhost:19092"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
}

func TestNewProducerWithoutBrokers(t *testing.T) {
	client, err := kafka.NewProducer(nil)
	if client != nil {
		client.Close()
	}
	if err == nil {
		t.Fatal("expected missing seed brokers error")
	}
}
