package kafka

import (
	"context"
	"net"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

type Broker struct {
	addresses []string
	dialer    *kafkago.Dialer
	transport *kafkago.Transport
}

func NewBroker(addresses []string, advertisedAddress string) *Broker {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	dial := dialer.DialContext
	if advertisedAddress != "" && len(addresses) == 1 {
		target := addresses[0]
		dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			if address == advertisedAddress {
				address = target
			}
			return dialer.DialContext(ctx, network, address)
		}
	}
	return &Broker{
		addresses: addresses,
		dialer:    &kafkago.Dialer{Timeout: 3 * time.Second, DialFunc: dial},
		transport: &kafkago.Transport{Dial: dial},
	}
}

func (b *Broker) Close() {
	b.transport.CloseIdleConnections()
}
