//go:build integration

package integration_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/wishlist/identity/internal/adapters/broker"
	"github.com/wishlist/identity/internal/outbox"

	"github.com/wishlist/identity/test/integration/testkit"
)

// TestOutboxRelay_PublishesToRedpanda covers the end-to-end
// outbox-relay contract from ADR 0003:
//
//   1. A Register call writes an outbox row in the same
//      transaction as the user row.
//   2. The relay, running against the same Postgres + Redpanda,
//      claims the batch and publishes to identity.events.v1.
//   3. The row's sent_at is non-null after the relay tick.
//   4. A consumer reading the same topic observes the message
//      with type=identity.events.v1/UserCreated.
func TestOutboxRelay_PublishesToRedpanda(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	// 1. Register through the HTTP handler so the outbox row is
	// created inside the user-insert transaction.
	body := map[string]any{
		"email":       "relay@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: status = %d, want 201", resp.StatusCode)
	}

	// 2. Capture the outbox row id BEFORE running the relay.
	var rowID int64
	if err := db.QueryRowContext(context.Background(),
		`SELECT id FROM outbox WHERE sent_at IS NULL ORDER BY id ASC LIMIT 1`,
	).Scan(&rowID); err != nil {
		t.Fatalf("read outbox row id: %v", err)
	}

	// 3. Start a relay. Run is a blocking loop on a 1s ticker.
	relayCtx, relayCancel := context.WithCancel(context.Background())
	defer relayCancel()
	pub := broker.New(c.KafkaBrokers, c.KafkaTopic, 10, 100*time.Millisecond)
	defer pub.Close()
	relay := &outbox.Relay{
		Repo:      srv.Repo,
		Publisher: pub,
		BatchSize: 10,
		Now:       time.Now,
	}
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		_ = relay.Run(relayCtx)
	}()

	// 4. Wait for sent_at to be populated on the row we captured.
	testkit.WaitFor(t, 10*time.Second, 100*time.Millisecond, func() (bool, error) {
		var sentAt *time.Time
		err := db.QueryRowContext(context.Background(),
			`SELECT sent_at FROM outbox WHERE id = $1`, rowID).Scan(&sentAt)
		if err != nil {
			return false, err
		}
		return sentAt != nil, nil
	})
	relayCancel()
	<-relayDone

	// 5. Consume from the topic. We use a partition-less reader so
	// we scan the entire topic from FirstOffset. With 6 partitions
	// per the AsyncAPI binding we open one reader per partition.
	hits := make(chan kafka.Message, 64)
	for p := 0; p < 6; p++ {
		p := p
		go func() {
			r := kafka.NewReader(kafka.ReaderConfig{
				Brokers:   c.KafkaBrokers,
				Topic:     c.KafkaTopic,
				Partition: p,
				MinBytes:  1,
				MaxBytes:  10e6,
			})
			defer r.Close()
			if err := r.SetOffset(kafka.FirstOffset); err != nil {
				return
			}
			readCtx, readCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer readCancel()
			for {
				m, err := r.ReadMessage(readCtx)
				if err != nil {
					return
				}
				select {
				case hits <- m:
				case <-readCtx.Done():
					return
				}
			}
		}()
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case m := <-hits:
			var typeHdr string
			for _, h := range m.Headers {
				if h.Key == "type" {
					typeHdr = string(h.Value)
					break
				}
			}
			if typeHdr == "identity.events.v1/UserCreated" {
				return // pass
			}
		case <-time.After(500 * time.Millisecond):
			continue
		}
	}
	t.Fatalf("did not observe UserCreated message within deadline")
}

// TestOutboxRelay_PartitionKeyEqualsUserId documents ADR 0003's
// partition-affinity rule: the Kafka message key MUST be the
// userId (i.e. aggregate id), so events for the same user stay
// ordered on a single partition.
func TestOutboxRelay_PartitionKeyEqualsUserId(t *testing.T) {
	c := testkit.SpinUp(t)
	db := testkit.NewTestDB(t, c)
	testkit.FlushRedis(t, c)
	srv := testkit.NewServer(t, c, db)

	body := map[string]any{
		"email":       "key@example.com",
		"password":    "correct-horse-battery-staple-42",
		"displayName": "Alex",
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost,
		"/v1/auth/register", testkit.JSONBody(t, body))
	req.Header.Set("Content-Type", "application/json")
	resp := testkit.Do(t, srv.Handler, req, testkit.NewCookieJar())
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: status = %d, want 201", resp.StatusCode)
	}

	var userID string
	if err := db.QueryRowContext(context.Background(),
		`SELECT aggregate_id FROM outbox ORDER BY id ASC LIMIT 1`,
	).Scan(&userID); err != nil {
		t.Fatalf("read aggregate_id: %v", err)
	}

	relayCtx, relayCancel := context.WithCancel(context.Background())
	defer relayCancel()
	pub := broker.New(c.KafkaBrokers, c.KafkaTopic, 10, 100*time.Millisecond)
	defer pub.Close()
	relay := &outbox.Relay{Repo: srv.Repo, Publisher: pub, BatchSize: 10, Now: time.Now}
	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		_ = relay.Run(relayCtx)
	}()

	hits := make(chan string, 64)
	for p := 0; p < 6; p++ {
		p := p
		go func() {
			r := kafka.NewReader(kafka.ReaderConfig{
				Brokers:   c.KafkaBrokers,
				Topic:     c.KafkaTopic,
				Partition: p,
				MinBytes:  1,
				MaxBytes:  10e6,
			})
			defer r.Close()
			if err := r.SetOffset(kafka.FirstOffset); err != nil {
				return
			}
			readCtx, readCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer readCancel()
			for {
				m, err := r.ReadMessage(readCtx)
				if err != nil {
					return
				}
				select {
				case hits <- string(m.Key):
				case <-readCtx.Done():
					return
				}
			}
		}()
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case k := <-hits:
			if k == userID {
				relayCancel()
				<-relayDone
				return // pass
			}
		case <-time.After(500 * time.Millisecond):
			continue
		}
	}
	relayCancel()
	<-relayDone
	t.Fatalf("did not observe a Kafka message with key=%s within deadline", userID)
}
