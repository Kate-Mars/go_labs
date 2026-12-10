package tripcommands

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

const (
	batchSize          = 8
	parallelPartitions = 4
)

type Consumer struct {
	client  *kgo.Client
	handler *Handler
	log     *slog.Logger
	cancel  context.CancelFunc
	done    chan struct{}
}

func NewConsumer(client *kgo.Client, handler *Handler, log *slog.Logger) *Consumer {
	return &Consumer{client: client, handler: handler, log: log}
}

func (c *Consumer) Start(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.done = make(chan struct{})
	go func() { defer close(c.done); defer c.client.Close(); defer cancel(); c.run(runCtx) }()
}

func (c *Consumer) Stop(ctx context.Context) error {
	c.cancel()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Consumer) run(ctx context.Context) {
	for ctx.Err() == nil {
		fetches := c.client.PollRecords(ctx, batchSize)
		if fetches.IsClientClosed() {
			return
		}
		for _, e := range fetches.Errors() {
			if ctx.Err() == nil {
				c.log.Error("Kafka fetch failed", "topic", e.Topic, "partition", e.Partition, "err", e.Err)
			}
		}
		if c.processBatch(ctx, fetches) { // back off only when delivery/commit failed, not business errors
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}

type partitionResult struct{ first, last, retry *kgo.Record }

func (c *Consumer) processBatch(ctx context.Context, fetches kgo.Fetches) bool {
	defer c.client.AllowRebalance()
	results := make(chan partitionResult, batchSize)
	slots := make(chan struct{}, parallelPartitions)
	var wg sync.WaitGroup
	fetches.EachPartition(func(p kgo.FetchTopicPartition) {
		if len(p.Records) == 0 {
			return
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() { defer wg.Done(); defer func() { <-slots }(); results <- c.processPartition(ctx, p.Records) }()
	})
	wg.Wait()
	close(results)
	return c.commitBatch(results)
}

func (c *Consumer) processPartition(ctx context.Context, records []*kgo.Record) partitionResult {
	result := partitionResult{first: records[0]}
	for _, r := range records {
		if ctx.Err() != nil {
			result.retry = r
			break
		}
		// Stop polling immediately, but allow the already-started message to finish.
		if err := c.handler.Handle(context.WithoutCancel(ctx), r); err != nil {
			c.log.Error("command delivery failed; offset not committed", "partition", r.Partition, "offset", r.Offset, "err", err)
			result.retry = r
			break
		}
		result.last = r
	}
	return result
}

func (c *Consumer) commitBatch(results <-chan partitionResult) bool {
	last := make([]*kgo.Record, 0, len(results))
	first := make([]*kgo.Record, 0, len(results))
	retry := make([]*kgo.Record, 0, len(results))
	for r := range results {
		first = append(first, r.first)
		if r.last != nil {
			last = append(last, r.last)
		}
		if r.retry != nil {
			retry = append(retry, r.retry)
		}
	}
	if len(last) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := c.client.CommitRecords(ctx, last...)
		cancel()
		if err != nil {
			c.log.Error("Kafka offset commit failed", "err", err)
			c.rewind(first)
			return true
		}
	}
	if len(retry) > 0 {
		c.rewind(retry)
		return true
	}
	return false
}

func (c *Consumer) rewind(records []*kgo.Record) {
	offsets := make(map[string]map[int32]kgo.EpochOffset)
	for _, r := range records {
		if offsets[r.Topic] == nil {
			offsets[r.Topic] = make(map[int32]kgo.EpochOffset)
		}
		offsets[r.Topic][r.Partition] = kgo.EpochOffset{Epoch: r.LeaderEpoch, Offset: r.Offset}
	}
	c.client.SetOffsets(offsets)
}
