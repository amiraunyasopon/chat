package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/account"
	"chat/internal/fanout"
	"chat/internal/history"
	"chat/internal/hub"
	"chat/internal/protocol"
	"chat/internal/ratelimit"

	"github.com/gorilla/websocket"
	"golang.org/x/time/rate"
)

type websocketAccountServiceStub struct{}

func (websocketAccountServiceStub) Register(context.Context, string, string) (account.User, error) {
	return account.User{}, nil
}

func (websocketAccountServiceStub) UpdateDisplayName(_ context.Context, userID account.UserID, displayName string) (account.User, error) {
	return account.User{ID: userID, Username: "alice", DisplayName: strings.TrimSpace(displayName)}, nil
}

func (websocketAccountServiceStub) Login(_ context.Context, username, password string) (account.User, error) {
	if !strings.EqualFold(username, "alice") || password != "correct horse battery" {
		return account.User{}, account.ErrInvalidCredentials
	}
	return account.User{ID: "account-1", Username: "alice", DisplayName: "Alice"}, nil
}

func TestWebSocketRejectsOversizedFrame(t *testing.T) {
	readErrors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			readErrors <- err
			return
		}
		defer conn.Close()

		_, err = newWebSocketConn(conn).Read(make([]byte, protocol.MaxLineBytes+3))
		readErrors <- err
	}))
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	defer conn.Close()

	if err := conn.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("a", protocol.MaxLineBytes+3))); err != nil {
		t.Fatalf("WriteMessage() error = %v", err)
	}

	if err := <-readErrors; !errors.Is(err, websocket.ErrReadLimit) {
		t.Fatalf("Read() error = %v, want %v", err, websocket.ErrReadLimit)
	}
}

func TestWebSocketRequiresLoginAndRejectsSecondAccountConnection(t *testing.T) {
	h := hub.New(websocketHistoryRepositoryStub{}, websocketFanoutBrokerStub{})
	go h.Run()

	server := httptest.NewServer(New(
		h,
		ratelimit.NewIPLimiter(rate.Limit(100), 100),
		websocketAccountServiceStub{},
		ratelimit.NewAuthAttemptLimiter(),
	))
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	first, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("first Dial() error = %v", err)
	}
	defer first.Close()

	if response := sendWebSocketCommand(t, first, "PING"); response != "ERR authenticate first with REGISTER or LOGIN" {
		t.Fatalf("pre-login PING response = %q", response)
	}
	if response := sendWebSocketCommand(t, first, "LOGIN Alice correct horse battery"); response != "* Welcome, Alice (@alice). Use NICK <name> to update your display name." {
		t.Fatalf("LOGIN welcome = %q", response)
	}
	if response := readWebSocketResponse(t, first); response != "OK authenticated as alice" {
		t.Fatalf("LOGIN response = %q", response)
	}
	if response := sendWebSocketCommand(t, first, "NICK Alice Example"); response != "OK display name is now Alice Example" {
		t.Fatalf("NICK response = %q", response)
	}

	second, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("second Dial() error = %v", err)
	}
	defer second.Close()
	if response := sendWebSocketCommand(t, second, "LOGIN alice correct horse battery"); response != "ERR account already connected or username unavailable" {
		t.Fatalf("second LOGIN response = %q", response)
	}
	if response := sendWebSocketCommand(t, second, "PING"); response != "ERR authenticate first with REGISTER or LOGIN" {
		t.Fatalf("second client PING response = %q", response)
	}
}

type websocketHistoryRepositoryStub struct{}

func (websocketHistoryRepositoryStub) SaveRoomMessage(context.Context, account.User, string) error {
	return nil
}

func (websocketHistoryRepositoryStub) SaveDirectMessage(
	_ context.Context,
	_ account.User,
	recipientUsername, _ string,
) (account.User, error) {
	return account.User{ID: account.UserID(recipientUsername), Username: recipientUsername}, nil
}

func (websocketHistoryRepositoryStub) DefaultRoomHistory(context.Context, int) ([]history.Message, error) {
	return nil, nil
}

func (websocketHistoryRepositoryStub) DirectHistory(context.Context, account.UserID, string, int) ([]history.Message, error) {
	return nil, nil
}

type websocketFanoutBrokerStub struct{}

func (websocketFanoutBrokerStub) Publish(context.Context, fanout.Event) error { return nil }
func (websocketFanoutBrokerStub) Events() <-chan fanout.Event                 { return nil }
func (websocketFanoutBrokerStub) Close() error                                { return nil }

func sendWebSocketCommand(t *testing.T, conn *websocket.Conn, command string) string {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(command)); err != nil {
		t.Fatalf("WriteMessage() error = %v", err)
	}
	return readWebSocketResponse(t, conn)
}

func readWebSocketResponse(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	_, message, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage() error = %v", err)
	}
	return strings.TrimSuffix(string(message), "\n")
}
