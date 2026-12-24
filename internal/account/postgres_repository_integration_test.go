package account

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRepositoryIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if config.ConnConfig.Database != "chat_test" {
		t.Fatalf("TEST_DATABASE_URL must target the isolated chat_test database, got %q", config.ConnConfig.Database)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("create PostgreSQL pool: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping PostgreSQL: %v", err)
	}
	t.Cleanup(pool.Close)

	repo := NewPostgresRepository(pool)
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("generate test username: %v", err)
	}
	username := "test_" + hex.EncodeToString(suffix[:])
	displayName := "TestUser"
	passwordHash := []byte{0x00, 0x7f, 0xff}

	user, err := repo.Create(ctx, username, displayName, passwordHash)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM users WHERE username = $1", username); err != nil {
			t.Errorf("clean up test account: %v", err)
		}
	})

	if user.ID == "" || user.Username != username || user.DisplayName != displayName {
		t.Fatalf("Create() user = %#v", user)
	}

	foundUser, foundHash, err := repo.FindByUsername(ctx, username)
	if err != nil {
		t.Fatalf("FindByUsername() error = %v", err)
	}
	if foundUser != user {
		t.Fatalf("FindByUsername() user = %#v, want %#v", foundUser, user)
	}
	if string(foundHash) != string(passwordHash) {
		t.Fatalf("FindByUsername() password hash = %v, want %v", foundHash, passwordHash)
	}

	updatedUser, err := repo.UpdateDisplayName(ctx, user.ID, "Updated Test User")
	if err != nil {
		t.Fatalf("UpdateDisplayName() error = %v", err)
	}
	if updatedUser.ID != user.ID || updatedUser.Username != username || updatedUser.DisplayName != "Updated Test User" {
		t.Fatalf("UpdateDisplayName() user = %#v", updatedUser)
	}
	foundUser, _, err = repo.FindByUsername(ctx, username)
	if err != nil {
		t.Fatalf("FindByUsername() after update error = %v", err)
	}
	if foundUser != updatedUser {
		t.Fatalf("FindByUsername() after update = %#v, want %#v", foundUser, updatedUser)
	}

	if _, err := repo.Create(ctx, username, displayName, passwordHash); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate Create() error = %v, want %v", err, ErrUsernameTaken)
	}
	if _, err := repo.Create(ctx, username+"-bad", displayName, passwordHash); !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("invalid username Create() error = %v, want %v", err, ErrInvalidUsername)
	}
	if _, _, err := repo.FindByUsername(ctx, username+"_missing"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("missing FindByUsername() error = %v, want %v", err, ErrAccountNotFound)
	}
}
