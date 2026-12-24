package account

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrAccountNotFound    = errors.New("account not found")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidDisplayName = errors.New("display name must be 1 to 32 Unicode code points with no control characters")
	ErrInvalidPassword    = errors.New("password must contain at least 8 characters and no more than 1024 bytes")
	ErrInvalidUsername    = errors.New("username must contain only ASCII letters, numbers, and underscores")
	ErrUsernameTaken      = errors.New("username already taken")
)

// UserID is a stable identifier that does not change when a username changes
type UserID string

// User contains profile fields safe to expose to chat features
type User struct {
	ID          UserID
	Username    string // Lowercase canonical username
	DisplayName string
}

// Service owns registration and credential verification
type Service interface {
	Register(ctx context.Context, username, password string) (User, error)
	Login(ctx context.Context, username, password string) (User, error)
	UpdateDisplayName(ctx context.Context, userID UserID, displayName string) (User, error)
}

// Repository persists accounts and their password hashes
type Repository interface {
	Create(ctx context.Context, normalizedUsername, displayName string, passwordHash []byte) (User, error)
	FindByUsername(ctx context.Context, normalizedUsername string) (User, []byte, error)
	UpdateDisplayName(ctx context.Context, userID UserID, displayName string) (User, error)
}

// NormalizeUsername validates the allowed ASCII username characters and
// returns the lowercase canonical form for storage and lookup
func NormalizeUsername(username string) (string, error) {
	if username == "" {
		return "", ErrInvalidUsername
	}

	for i := 0; i < len(username); i++ {
		char := username[i]
		if !((char >= 'a' && char <= 'z') ||
			(char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') ||
			char == '_') {
			return "", ErrInvalidUsername
		}
	}

	return strings.ToLower(username), nil
}
