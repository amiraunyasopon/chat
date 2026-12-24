package history

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"chat/internal/account"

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

	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("generate test usernames: %v", err)
	}
	prefix := "hist_" + hex.EncodeToString(suffix[:])
	userRepository := account.NewPostgresRepository(pool)
	alice := createHistoryTestUser(t, ctx, userRepository, prefix+"_alice")
	bob := createHistoryTestUser(t, ctx, userRepository, prefix+"_bob")
	charlie := createHistoryTestUser(t, ctx, userRepository, prefix+"_charlie")
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(cleanupCtx,
			"DELETE FROM users WHERE username IN ($1, $2, $3)",
			alice.Username, bob.Username, charlie.Username,
		); err != nil {
			t.Errorf("clean up history test users: %v", err)
		}
	})

	repository := NewPostgresRepository(pool)
	for _, text := range []string{"room one", "room two", "room three"} {
		if err := repository.SaveRoomMessage(ctx, alice, text); err != nil {
			t.Fatalf("SaveRoomMessage(%q) error = %v", text, err)
		}
	}
	resolvedBob, err := repository.SaveDirectMessage(ctx, alice, bob.Username, "alice to bob")
	if err != nil {
		t.Fatalf("SaveDirectMessage(alice to bob) error = %v", err)
	}
	if resolvedBob != bob {
		t.Fatalf("SaveDirectMessage() recipient = %#v, want %#v", resolvedBob, bob)
	}
	if _, err := repository.SaveDirectMessage(ctx, bob, alice.Username, "bob to alice"); err != nil {
		t.Fatalf("SaveDirectMessage(bob to alice) error = %v", err)
	}
	if _, err := repository.SaveDirectMessage(ctx, alice, charlie.Username, "alice to charlie"); err != nil {
		t.Fatalf("SaveDirectMessage(alice to charlie) error = %v", err)
	}

	roomMessages, err := repository.DefaultRoomHistory(ctx, 2)
	if err != nil {
		t.Fatalf("DefaultRoomHistory() error = %v", err)
	}
	assertHistoryMessages(t, roomMessages,
		historyMessage(alice, "room two"),
		historyMessage(alice, "room three"),
	)

	aliceBobMessages, err := repository.DirectHistory(ctx, alice.ID, bob.Username, 20)
	if err != nil {
		t.Fatalf("DirectHistory(alice, bob) error = %v", err)
	}
	assertHistoryMessages(t, aliceBobMessages,
		historyMessage(alice, "alice to bob"),
		historyMessage(bob, "bob to alice"),
	)
	bobAliceMessages, err := repository.DirectHistory(ctx, bob.ID, alice.Username, 20)
	if err != nil {
		t.Fatalf("DirectHistory(bob, alice) error = %v", err)
	}
	assertHistoryMessages(t, bobAliceMessages, aliceBobMessages...)

	unrelatedMessages, err := repository.DirectHistory(ctx, charlie.ID, bob.Username, 20)
	if err != nil {
		t.Fatalf("DirectHistory(charlie, bob) error = %v", err)
	}
	if len(unrelatedMessages) != 0 {
		t.Fatalf("unrelated participant history = %#v, want empty", unrelatedMessages)
	}
	if _, err := repository.DirectHistory(ctx, alice.ID, prefix+"_missing", 20); !errors.Is(err, ErrParticipantNotFound) {
		t.Fatalf("DirectHistory(missing user) error = %v, want %v", err, ErrParticipantNotFound)
	}
	if _, err := repository.SaveDirectMessage(ctx, alice, prefix+"_missing", "unknown"); !errors.Is(err, ErrParticipantNotFound) {
		t.Fatalf("SaveDirectMessage(missing user) error = %v, want %v", err, ErrParticipantNotFound)
	}
	if _, err := repository.DefaultRoomHistory(ctx, MaxLimit+1); !errors.Is(err, ErrInvalidLimit) {
		t.Fatalf("DefaultRoomHistory(invalid limit) error = %v, want %v", err, ErrInvalidLimit)
	}
}

func createHistoryTestUser(
	t *testing.T,
	ctx context.Context,
	repository account.Repository,
	username string,
) account.User {
	t.Helper()
	user, err := repository.Create(ctx, username, username, []byte("integration-test-hash"))
	if err != nil {
		t.Fatalf("Create(%q) error = %v", username, err)
	}
	return user
}

func historyMessage(sender account.User, text string) Message {
	return Message{
		SenderUsername:    sender.Username,
		SenderDisplayName: sender.DisplayName,
		Text:              text,
	}
}

func assertHistoryMessages(t *testing.T, got []Message, want ...Message) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("history length = %d, want %d; messages: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("history[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}
}
