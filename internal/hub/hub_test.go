package hub

import (
	"bufio"
	"errors"
	"io"
	"net"
	"testing"

	"chat/internal/account"
	"chat/internal/client"
	"chat/internal/ratelimit"
)

func TestHubAllowsOnlyOneActiveConnectionPerAccount(t *testing.T) {
	h := New()
	runDone := make(chan struct{})
	go func() {
		h.Run()
		close(runDone)
	}()

	user := account.User{ID: "user-1", Username: "alice"}
	first, firstPeer, firstReader := newHubTestClient(h)
	second, secondPeer, secondReader := newHubTestClient(h)

	if !h.Register(first, user) {
		t.Fatal("first account connection was rejected")
	}
	if got := readHubLine(t, firstReader); got != "* Welcome, alice. Use NICK <name> to change it." {
		t.Fatalf("welcome = %q", got)
	}

	h.Nickname(client.Nickname{User: first, Nickname: "alice-renamed"})
	if got := readHubLine(t, firstReader); got != "OK nickname is now alice-renamed" {
		t.Fatalf("nickname response = %q", got)
	}
	if h.Register(second, user) {
		t.Fatal("second connection for the active account was admitted after NICK")
	}

	h.Unregister(first)
	if _, err := firstReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("first connection shutdown error = %v, want EOF", err)
	}
	if !h.Register(second, user) {
		t.Fatal("account could not reconnect after the first connection closed")
	}
	if got := readHubLine(t, secondReader); got != "* Welcome, alice. Use NICK <name> to change it." {
		t.Fatalf("reconnect welcome = %q", got)
	}

	h.Unregister(second)
	if _, err := secondReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("second connection shutdown error = %v, want EOF", err)
	}
	firstPeer.Close()
	secondPeer.Close()
	close(h.events)
	<-runDone
}

func newHubTestClient(h *Hub) (*client.Client, net.Conn, *bufio.Reader) {
	serverConn, peerConn := net.Pipe()
	cl := client.New(serverConn, h, nil, "192.0.2.60", ratelimit.NewAuthAttemptLimiter())
	go cl.WriteLoop()
	return cl, peerConn, bufio.NewReader(peerConn)
}

func readHubLine(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() error = %v", err)
	}
	return line[:len(line)-1]
}
