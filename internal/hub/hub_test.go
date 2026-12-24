package hub

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"testing"

	"chat/internal/account"
	"chat/internal/client"
	"chat/internal/history"
	"chat/internal/ratelimit"
)

func TestHubAllowsOnlyOneActiveConnectionPerAccount(t *testing.T) {
	h := New(newMemoryHistoryRepository())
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
	h := New(newMemoryHistoryRepository())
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

func TestHubPersistsAndRetrievesRoomAndParticipantHistory(t *testing.T) {
	historyRepository := newMemoryHistoryRepository()
	h := New(historyRepository)
	runDone := make(chan struct{})
	go func() {
		h.Run()
		close(runDone)
	}()

	alice, alicePeer, aliceReader := newHubTestClient(h)
	bob, bobPeer, bobReader := newHubTestClient(h)
	aliceUser := account.User{ID: "alice-id", Username: "alice", DisplayName: "Alice"}
	bobUser := account.User{ID: "bob-id", Username: "bob", DisplayName: "Bob"}
	if !h.Register(alice, aliceUser) {
		t.Fatal("alice was not admitted")
	}
	readHubLine(t, aliceReader)
	if !h.Register(bob, bobUser) {
		t.Fatal("bob was not admitted")
	}
	readHubLine(t, bobReader)
	readHubLine(t, aliceReader)

	h.Broadcast(client.Message{From: alice, Text: "room one"})
	if got := readHubLine(t, bobReader); got != "Alice (@alice): room one" {
		t.Fatalf("live room message = %q", got)
	}
	h.DirectMessage(client.DirectMessage{From: alice, To: "bob", Text: "private one"})
	if got := readHubLine(t, bobReader); got != "Alice (@alice): private one" {
		t.Fatalf("live direct message = %q", got)
	}
	h.DirectMessage(client.DirectMessage{From: bob, To: "alice", Text: "private two"})
	if got := readHubLine(t, aliceReader); got != "Bob (@bob): private two" {
		t.Fatalf("reverse direct message = %q", got)
	}

	h.History(client.HistoryRequest{User: alice, Limit: 20})
	assertHubHistory(t, aliceReader, "* lobby history (1 messages)", "Alice (@alice): room one")
	h.DirectHistory(client.DirectHistoryRequest{User: alice, Username: "@bob", Limit: 20})
	assertHubHistory(t, aliceReader, "* DM with @bob history (2 messages)",
		"Alice (@alice): private one",
		"Bob (@bob): private two",
	)
	h.DirectHistory(client.DirectHistoryRequest{User: bob, Username: "alice", Limit: 20})
	assertHubHistory(t, bobReader, "* DM with @alice history (2 messages)",
		"Alice (@alice): private one",
		"Bob (@bob): private two",
	)

	h.Unregister(alice)
	if _, err := aliceReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("alice shutdown error = %v, want EOF", err)
	}
	readHubLine(t, bobReader)
	h.Unregister(bob)
	if _, err := bobReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("bob shutdown error = %v, want EOF", err)
	}
	alicePeer.Close()
	bobPeer.Close()
	close(h.events)
	<-runDone
}

func TestHubOnlyAllowsDefaultRoomHistoryInLobby(t *testing.T) {
	h := New(newMemoryHistoryRepository())
	runDone := make(chan struct{})
	go func() {
		h.Run()
		close(runDone)
	}()

	alice, alicePeer, aliceReader := newHubTestClient(h)
	if !h.Register(alice, account.User{ID: "alice-id", Username: "alice", DisplayName: "Alice"}) {
		t.Fatal("alice was not admitted")
	}
	readHubLine(t, aliceReader)

	h.JoinRoom(client.Switch{User: alice, Room: "side"})
	if got := readHubLine(t, aliceReader); got != "OK side joined" {
		t.Fatalf("JOIN response = %q", got)
	}
	h.History(client.HistoryRequest{User: alice, Limit: history.DefaultLimit})
	if got := readHubLine(t, aliceReader); got != "ERR HISTORY is only available in the lobby" {
		t.Fatalf("HISTORY response outside lobby = %q", got)
	}

	h.Unregister(alice)
	if _, err := aliceReader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("alice shutdown error = %v, want EOF", err)
	}
	alicePeer.Close()
	close(h.events)
	<-runDone
}

func assertHubHistory(t *testing.T, reader *bufio.Reader, header string, messages ...string) {
	t.Helper()
	if got := readHubLine(t, reader); got != header {
		t.Fatalf("history header = %q, want %q", got, header)
	}
	for _, want := range messages {
		if got := readHubLine(t, reader); got != want {
			t.Fatalf("history message = %q, want %q", got, want)
		}
	}
	if got := readHubLine(t, reader); got != "* End of history" {
		t.Fatalf("history terminator = %q", got)
	}
}

type memoryHistoryRepository struct {
	users   map[account.UserID]account.User
	rooms   []history.Message
	directs map[string][]history.Message
}

func newMemoryHistoryRepository() *memoryHistoryRepository {
	return &memoryHistoryRepository{
		users:   make(map[account.UserID]account.User),
		directs: make(map[string][]history.Message),
	}
}

func (r *memoryHistoryRepository) SaveRoomMessage(_ context.Context, sender account.User, text string) error {
	r.users[sender.ID] = sender
	r.rooms = append(r.rooms, historyMessage(sender, text))
	return nil
}

func (r *memoryHistoryRepository) SaveDirectMessage(
	_ context.Context,
	sender, recipient account.User,
	text string,
) error {
	r.users[sender.ID] = sender
	r.users[recipient.ID] = recipient
	r.directs[directHistoryKey(sender.ID, recipient.ID)] = append(
		r.directs[directHistoryKey(sender.ID, recipient.ID)],
		historyMessage(sender, text),
	)
	return nil
}

func (r *memoryHistoryRepository) DefaultRoomHistory(_ context.Context, limit int) ([]history.Message, error) {
	return lastHistoryMessages(r.rooms, limit), nil
}

func (r *memoryHistoryRepository) DirectHistory(
	_ context.Context,
	requesterID account.UserID,
	username string,
	limit int,
) ([]history.Message, error) {
	var participantID account.UserID
	for userID, user := range r.users {
		if user.Username == username {
			participantID = userID
			break
		}
	}
	if participantID == "" {
		return nil, history.ErrParticipantNotFound
	}
	return lastHistoryMessages(r.directs[directHistoryKey(requesterID, participantID)], limit), nil
}

func historyMessage(sender account.User, text string) history.Message {
	return history.Message{
		SenderUsername:    sender.Username,
		SenderDisplayName: sender.DisplayName,
		Text:              text,
	}
}

func directHistoryKey(first, second account.UserID) string {
	if first > second {
		first, second = second, first
	}
	return string(first) + "|" + string(second)
}

func lastHistoryMessages(messages []history.Message, limit int) []history.Message {
	if len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	return append([]history.Message(nil), messages...)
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
