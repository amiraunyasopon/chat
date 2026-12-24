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

	user := account.User{ID: "user-1", Username: "alice", DisplayName: "Alice"}
	first, firstPeer, firstReader := newHubTestClient(h)
	second, secondPeer, secondReader := newHubTestClient(h)

	if !h.Register(first, user) {
		t.Fatal("first account connection was rejected")
	}
	if got := readHubLine(t, firstReader); got != "* Welcome, Alice (@alice). Use NICK <name> to update your display name." {
		t.Fatalf("welcome = %q", got)
	}

	h.Nickname(client.Nickname{User: first, DisplayName: "Alice Renamed"})
	if got := readHubLine(t, firstReader); got != "OK display name is now Alice Renamed" {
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
	if got := readHubLine(t, secondReader); got != "* Welcome, Alice (@alice). Use NICK <name> to update your display name." {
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

func TestHubFormatsMessagesFromReusableProfiles(t *testing.T) {
	h := New()
	runDone := make(chan struct{})
	go func() {
		h.Run()
		close(runDone)
	}()

	alice, alicePeer, aliceReader := newHubTestClient(h)
	bob, bobPeer, bobReader := newHubTestClient(h)
	aliceUser := account.User{ID: "alice-id", Username: "alice", DisplayName: "Alice Smith"}
	bobUser := account.User{ID: "bob-id", Username: "bob", DisplayName: "Bob Jones"}

	if !h.Register(alice, aliceUser) {
		t.Fatal("alice was not admitted")
	}
	if got := readHubLine(t, aliceReader); got != "* Welcome, Alice Smith (@alice). Use NICK <name> to update your display name." {
		t.Fatalf("alice welcome = %q", got)
	}
	if !h.Register(bob, bobUser) {
		t.Fatal("bob was not admitted")
	}
	if got := readHubLine(t, bobReader); got != "* Welcome, Bob Jones (@bob). Use NICK <name> to update your display name." {
		t.Fatalf("bob welcome = %q", got)
	}
	if got := readHubLine(t, aliceReader); got != "* Bob Jones (@bob) joined" {
		t.Fatalf("room join event = %q", got)
	}

	h.Broadcast(client.Message{From: alice, Text: "Hello room"})
	if got := readHubLine(t, bobReader); got != "Alice Smith (@alice): Hello room" {
		t.Fatalf("room message = %q", got)
	}
	h.DirectMessage(client.DirectMessage{From: alice, To: "@bob", Text: "Hello DM"})
	if got := readHubLine(t, bobReader); got != "Alice Smith (@alice): Hello DM" {
		t.Fatalf("direct message = %q", got)
	}

	h.Nickname(client.Nickname{User: alice, DisplayName: "Alice Updated"})
	if got := readHubLine(t, aliceReader); got != "OK display name is now Alice Updated" {
		t.Fatalf("NICK response = %q", got)
	}
	h.Broadcast(client.Message{From: alice, Text: "Updated profile"})
	if got := readHubLine(t, bobReader); got != "Alice Updated (@alice): Updated profile" {
		t.Fatalf("message after profile update = %q", got)
	}

	h.Unregister(alice)
	if _, err := aliceReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("alice shutdown error = %v, want EOF", err)
	}
	if got := readHubLine(t, bobReader); got != "* Alice Updated (@alice) left" {
		t.Fatalf("alice leave event = %q", got)
	}
	h.Unregister(bob)
	if _, err := bobReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("bob shutdown error = %v, want EOF", err)
	}
	alicePeer.Close()
	bobPeer.Close()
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
