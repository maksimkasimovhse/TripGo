package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/metric"
)

func (b *Broker) ObserveConsumerLag(group, topic string, meter metric.Meter, logger *slog.Logger) error {
	client := &kafkago.Client{Addr: kafkago.TCP(b.addresses...), Transport: b.transport}
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithUnit("{message}"))
	if err != nil {
		return fmt.Errorf("create consumer lag gauge: %w", err)
	}
	_, err = meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		lag, err := consumerLag(ctx, client, group, topic)
		if err != nil {
			logger.WarnContext(ctx, "collect trip command consumer lag", "error", err)
			return nil
		}
		observer.ObserveInt64(gauge, lag)
		return nil
	}, gauge)
	if err != nil {
		return fmt.Errorf("register consumer lag gauge: %w", err)
	}
	return nil
}

func consumerLag(ctx context.Context, client *kafkago.Client, group, topic string) (int64, error) {
	metadata, err := client.Metadata(ctx, &kafkago.MetadataRequest{Topics: []string{topic}})
	if err != nil {
		return 0, err
	}
	if len(metadata.Topics) != 1 || metadata.Topics[0].Name != topic {
		return 0, fmt.Errorf("missing metadata for topic %q", topic)
	}
	if err := metadata.Topics[0].Error; err != nil {
		return 0, err
	}
	var partitions []int
	var requests []kafkago.OffsetRequest
	for _, partition := range metadata.Topics[0].Partitions {
		partitions = append(partitions, partition.ID)
		requests = append(requests, kafkago.FirstOffsetOf(partition.ID), kafkago.LastOffsetOf(partition.ID))
	}
	committed, err := client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{GroupID: group, Topics: map[string][]int{topic: partitions}})
	if err != nil {
		return 0, err
	}
	if committed.Error != nil {
		return 0, committed.Error
	}
	positions := make(map[int]int64, len(partitions))
	for _, partition := range committed.Topics[topic] {
		if partition.Error != nil {
			return 0, partition.Error
		}
		positions[partition.Partition] = partition.CommittedOffset
	}
	bounds, err := client.ListOffsets(ctx, &kafkago.ListOffsetsRequest{Topics: map[string][]kafkago.OffsetRequest{topic: requests}})
	if err != nil {
		return 0, err
	}
	var lag int64
	for _, partition := range bounds.Topics[topic] {
		if partition.Error != nil {
			return 0, partition.Error
		}
		lag += max(0, partition.LastOffset-max(partition.FirstOffset, positions[partition.Partition]))
	}
	return lag, nil
}
