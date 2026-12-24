package fanout

import (
	"context"
	"os"
	"testing"
	"time"

	"chat/internal/account"
)

func TestRedisBrokerIntegration(t *testing.T) {
	redisURL := os.Getenv("TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("TEST_REDIS_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	first, err := NewRedisBroker(ctx, redisURL)
	if err != nil {
		t.Fatalf("create first Redis broker: %v", err)
	}
	defer first.Close()
	second, err := NewRedisBroker(ctx, redisURL)
	if err != nil {
		t.Fatalf("create second Redis broker: %v", err)
	}
	defer second.Close()

	event := Event{
		Kind:        DirectMessage,
		RecipientID: "recipient-id",
		Sender:      account.User{ID: "sender-id", Username: "alice", DisplayName: "Alice"},
		Text:        "redis integration event",
	}
	if err := first.Publish(ctx, event); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}

	select {
	case got := <-second.Events():
		if got != event {
			t.Fatalf("received event = %#v, want %#v", got, event)
		}
	case <-ctx.Done():
		t.Fatal("second broker did not receive published event")
	}
	select {
	case got := <-first.Events():
		t.Fatalf("origin broker received its own event: %#v", got)
	case <-time.After(100 * time.Millisecond):
	}
}
