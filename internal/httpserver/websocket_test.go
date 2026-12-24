package httpserver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/protocol"

	"github.com/gorilla/websocket"
)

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
