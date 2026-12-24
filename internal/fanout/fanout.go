package fanout

import (
	"context"

	"chat/internal/account"
)

type Kind string

const (
	RoomMessage   Kind = "room_message"
	DirectMessage Kind = "direct_message"
)

type Event struct {
	Kind        Kind
	Room        string
	RecipientID account.UserID
	Sender      account.User
	Text        string
}

type Broker interface {
	Publish(ctx context.Context, event Event) error
	Events() <-chan Event
	Close() error
}
