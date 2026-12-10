package kafka

import kafkago "github.com/segmentio/kafka-go"

func (b *Broker) NewWriter(topic string) *kafkago.Writer {
	return &kafkago.Writer{
		Addr:         kafkago.TCP(b.addresses...),
		Topic:        topic,
		Balancer:     &kafkago.Hash{},
		RequiredAcks: kafkago.RequireAll,
		BatchSize:    1,
		MaxAttempts:  1,
		Transport:    b.transport,
	}
}
