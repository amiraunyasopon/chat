package history

import (
	"context"
	"errors"

	"chat/internal/account"
)

const (
	DefaultRoomName = "lobby"
	DefaultLimit    = 20
	MaxLimit        = 100
)

var (
	ErrInvalidLimit        = errors.New("history limit must be between 1 and 100")
	ErrParticipantNotFound = errors.New("history participant not found")
)

type Message struct {
	SenderUsername    string
	SenderDisplayName string
	Text              string
}

type Repository interface {
	SaveRoomMessage(ctx context.Context, sender account.User, text string) error
	SaveDirectMessage(ctx context.Context, sender account.User, recipientUsername, text string) (account.User, error)
	DefaultRoomHistory(ctx context.Context, limit int) ([]Message, error)
	DirectHistory(ctx context.Context, requesterID account.UserID, username string, limit int) ([]Message, error)
}
