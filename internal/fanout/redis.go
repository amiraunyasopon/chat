package fanout

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/redis/go-redis/v9"
)

const (
	channelName    = "chat:live:v1"
	eventBufferLen = 256
)

var ErrRedisURLRequired = errors.New("REDIS_URL is required")

type redisEnvelope struct {
	Origin string `json:"origin"`
	Event  Event  `json:"event"`
}

type RedisBroker struct {
	client     *redis.Client
	pubsub     *redis.PubSub
	events     chan Event
	instanceID string
	ctx        context.Context
	cancel     context.CancelFunc
	closeOnce  sync.Once
}

var _ Broker = (*RedisBroker)(nil)

func NewRedisBroker(ctx context.Context, redisURL string) (*RedisBroker, error) {
	if redisURL == "" {
		return nil, ErrRedisURLRequired
	}
	options, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse REDIS_URL: %w", err)
	}

	client := redis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		return nil, fmt.Errorf("connect to Redis: %w", err)
	}
	instanceID, err := newInstanceID()
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("create Redis fanout instance ID: %w", err)
	}

	subscriptionContext, cancel := context.WithCancel(context.Background())
	pubsub := client.Subscribe(subscriptionContext, channelName)
	if _, err := pubsub.Receive(ctx); err != nil {
		cancel()
		pubsub.Close()
		client.Close()
		return nil, fmt.Errorf("subscribe to Redis fanout: %w", err)
	}

	broker := &RedisBroker{
		client:     client,
		pubsub:     pubsub,
		events:     make(chan Event, eventBufferLen),
		instanceID: instanceID,
		ctx:        subscriptionContext,
		cancel:     cancel,
	}
	go broker.readEvents()
	return broker, nil
}

func (b *RedisBroker) Publish(ctx context.Context, event Event) error {
	payload, err := json.Marshal(redisEnvelope{Origin: b.instanceID, Event: event})
	if err != nil {
		return fmt.Errorf("encode Redis fanout event: %w", err)
	}
	if err := b.client.Publish(ctx, channelName, payload).Err(); err != nil {
		return fmt.Errorf("publish Redis fanout event: %w", err)
	}
	return nil
}

func (b *RedisBroker) Events() <-chan Event {
	return b.events
}

func (b *RedisBroker) Close() error {
	var closeErr error
	b.closeOnce.Do(func() {
		b.cancel()
		if err := b.pubsub.Close(); err != nil {
			closeErr = fmt.Errorf("close Redis subscription: %w", err)
		}
		if err := b.client.Close(); err != nil && closeErr == nil {
			closeErr = fmt.Errorf("close Redis client: %w", err)
		}
	})
	return closeErr
}

func (b *RedisBroker) readEvents() {
	defer close(b.events)
	for message := range b.pubsub.Channel() {
		var envelope redisEnvelope
		if err := json.Unmarshal([]byte(message.Payload), &envelope); err != nil {
			log.Printf("Discarding invalid Redis fanout event: %v", err)
			continue
		}
		if envelope.Origin == b.instanceID {
			continue
		}
		select {
		case b.events <- envelope.Event:
		case <-b.ctx.Done():
			return
		}
	}
	if b.ctx.Err() == nil {
		log.Printf("Redis Pub/Sub event stream closed")
	}
}

func newInstanceID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}
