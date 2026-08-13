// Package broker implements the Redpanda/Kafka publisher used by the
// outbox relay. The publisher is the relay's only communication path
// to the broker; the production code never calls Send directly.
package broker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/segmentio/kafka-go"
)

// Message is the broker-side view of an outbox record. We use a
// dedicated type here (rather than importing outbox) to avoid an
// import cycle: the outbox relay imports broker, and broker imports
// outbox. Defining the broker's input type here breaks the cycle.
type Message struct {
	ID          string
	AggregateID string
	Payload     []byte
	Headers     map[string]string
	CreatedAt   time.Time
}

// Publisher is the port.
type Publisher interface {
	Publish(ctx context.Context, records []Message) error
	Close() error
}

// KafkaPublisher is the standard implementation.
type KafkaPublisher struct {
	Writer  *kafka.Writer
	Brokers []string
	Topic   string
}

// New returns a writer configured for the identity.events.v1 topic.
// The writer is async + required-acks=-1 (acks=all) to guarantee
// partition durability before we mark an outbox row sent.
func New(brokers []string, topic string, batchSize int, batchInterval time.Duration) *KafkaPublisher {
	w := &kafka.Writer{
		Addr:                   kafka.TCP(brokers...),
		Topic:                  topic,
		Balancer:               &kafka.Hash{},
		RequiredAcks:           kafka.RequireAll,
		Async:                  false,
		BatchSize:              batchSize,
		BatchTimeout:           batchInterval,
		WriteTimeout:           5 * time.Second,
		ReadTimeout:            5 * time.Second,
		AllowAutoTopicCreation: false,
	}
	return &KafkaPublisher{Writer: w, Brokers: brokers, Topic: topic}
}

// Publish sends one Kafka message per record. The message key is the
// aggregate_id (built per partition rule), the value is the payload,
// and the headers carry the type/producer/traceId metadata.
func (p *KafkaPublisher) Publish(ctx context.Context, records []Message) error {
	if len(records) == 0 {
		return nil
	}
	msgs := make([]kafka.Message, 0, len(records))
	for _, r := range records {
		key := r.AggregateID
		if k, ok := r.Headers["partition"]; ok && k != "" {
			key = k
		}
		headers := make([]kafka.Header, 0, len(r.Headers)+2)
		for k, v := range r.Headers {
			headers = append(headers, kafka.Header{Key: k, Value: []byte(v)})
		}
		// Always include the wire message id for inbox dedup.
		if _, ok := r.Headers["messageId"]; !ok {
			headers = append(headers, kafka.Header{Key: "messageId", Value: []byte(r.ID)})
		}
		msgs = append(msgs, kafka.Message{
			Key:     []byte(key),
			Value:   r.Payload,
			Headers: headers,
			Time:    r.CreatedAt,
		})
	}
	if err := p.Writer.WriteMessages(ctx, msgs...); err != nil {
		return fmt.Errorf("kafka write: %w", err)
	}
	return nil
}

// Close shuts down the underlying writer.
func (p *KafkaPublisher) Close() error {
	if p.Writer == nil {
		return nil
	}
	return p.Writer.Close()
}

// HealthCheck pings the brokers to confirm the relay can publish.
func (p *KafkaPublisher) HealthCheck(ctx context.Context) error {
	if len(p.Brokers) == 0 {
		return errors.New("no brokers configured")
	}
	// TCP-level check; the broker advertises a listener on this port.
	// If it accepts and closes cleanly, the broker is at least up.
	for _, b := range p.Brokers {
		d := net.Dialer{Timeout: 2 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", b)
		if err != nil {
			return fmt.Errorf("dial %s: %w", b, err)
		}
		_ = conn.Close()
	}
	return nil
}
