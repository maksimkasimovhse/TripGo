package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

const commandParallelism = 4

type Consumer struct {
	config kafkago.ConsumerGroupConfig
	group  *kafkago.ConsumerGroup
	handle func(context.Context, kafkago.Message) error
	logger *slog.Logger
	cancel context.CancelFunc
	done   chan struct{}
}

func StartConsumer(brokers []string, groupID, topic string, handle func(context.Context, kafkago.Message) error, logger *slog.Logger) (*Consumer, error) {
	config := kafkago.ConsumerGroupConfig{
		ID: groupID, Topics: []string{topic}, Brokers: brokers,
		Dialer: &kafkago.Dialer{Timeout: 3 * time.Second}, StartOffset: kafkago.FirstOffset,
	}
	group, err := kafkago.NewConsumerGroup(config)
	if err != nil {
		return nil, fmt.Errorf("start command consumer group: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Consumer{config: config, group: group, handle: handle, logger: logger, cancel: cancel, done: make(chan struct{})}
	go c.run(ctx)
	return c, nil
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
	defer close(c.done)
	defer func() {
		if err := c.group.Close(); err != nil {
			c.logger.ErrorContext(ctx, "close command consumer group", "error", err)
		}
	}()

	var generations sync.WaitGroup
	defer generations.Wait()
	for ctx.Err() == nil {
		generation, err := c.group.Next(ctx)
		if err != nil {
			if ctx.Err() == nil {
				c.logger.ErrorContext(ctx, "join command consumer group", "error", err)
			}
			continue
		}
		generations.Add(1)
		generation.Start(func(genCtx context.Context) {
			defer generations.Done()
			c.consumeGeneration(ctx, genCtx, generation)
		})
	}
}

func (c *Consumer) consumeGeneration(ctx, genCtx context.Context, generation *kafkago.Generation) {
	pollCtx, stopPolling := context.WithCancel(genCtx)
	defer stopPolling()
	stopOnShutdown := context.AfterFunc(ctx, stopPolling)
	defer stopOnShutdown()

	slots := make(chan struct{}, commandParallelism)
	var partitions sync.WaitGroup
	assigned := false
	for topic, assignments := range generation.Assignments {
		for _, assignment := range assignments {
			assigned = true
			partitions.Go(func() {
				err := c.consumePartition(pollCtx, genCtx, generation, topic, assignment, slots)
				if err != nil && pollCtx.Err() == nil {
					c.logger.ErrorContext(genCtx, "consume command partition", "partition", assignment.ID, "error", err)
					stopPolling()
				}
			})
		}
	}
	if !assigned {
		<-pollCtx.Done()
	}
	partitions.Wait()
	if ctx.Err() == nil && genCtx.Err() == nil && pollCtx.Err() != nil {
		// Avoid spinning through generations while the broker cannot accept the DLQ or offset commit.
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-genCtx.Done():
		case <-timer.C:
		}
	}
}

func (c *Consumer) consumePartition(pollCtx, genCtx context.Context, generation *kafkago.Generation, topic string, assignment kafkago.PartitionAssignment, slots chan struct{}) error {
	reader := kafkago.NewReader(kafkago.ReaderConfig{
		Brokers: c.config.Brokers, Dialer: c.config.Dialer,
		Topic: topic, Partition: assignment.ID, QueueCapacity: 1, MaxWait: time.Second,
	})
	defer func() {
		if err := reader.Close(); err != nil {
			c.logger.WarnContext(genCtx, "close command partition reader", "partition", assignment.ID, "error", err)
		}
	}()
	if err := reader.SetOffset(assignment.Offset); err != nil {
		return fmt.Errorf("set command offset: %w", err)
	}

	for pollCtx.Err() == nil {
		message, err := reader.FetchMessage(pollCtx)
		if err != nil {
			return fmt.Errorf("fetch command: %w", err)
		}
		select {
		case slots <- struct{}{}:
		case <-pollCtx.Done():
			return nil
		}
		if pollCtx.Err() != nil {
			<-slots
			return nil
		}
		err = c.handleMessage(genCtx, generation, message)
		<-slots
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Consumer) handleMessage(ctx context.Context, generation *kafkago.Generation, message kafkago.Message) error {
	if err := c.handle(ctx, message); err != nil {
		return err
	}
	// The coordinator stores the position of the next record to read.
	if err := generation.CommitOffsets(map[string]map[int]int64{
		message.Topic: {message.Partition: message.Offset + 1},
	}); err != nil {
		return fmt.Errorf("commit command offset %d: %w", message.Offset, err)
	}
	return nil
}
