package client

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"testing"

	"chat/internal/account"
)

type accountServiceStub struct {
	registerUser     string
	registerPassword string
	loginUser        string
	loginPassword    string
	registerErr      error
	loginErr         error
	user             account.User
}

func (s *accountServiceStub) Register(_ context.Context, username, password string) (account.User, error) {
	s.registerUser = username
	s.registerPassword = password
	return s.user, s.registerErr
}

func (s *accountServiceStub) Login(_ context.Context, username, password string) (account.User, error) {
	s.loginUser = username
	s.loginPassword = password
	return s.user, s.loginErr
}

type clientHandlerStub struct {
	registeredUser account.User
	registerCalls  int
	registerOK     bool
}

func (s *clientHandlerStub) Register(c *Client, user account.User) bool {
	s.registeredUser = user
	s.registerCalls++
	if s.registerOK {
		c.Send(fmt.Sprintf("* Welcome, %s. Use NICK <name> to change it.", user.Username))
	}
	return s.registerOK
}

func (s *clientHandlerStub) Unregister(c *Client) { c.Shutdown() }
func (s *clientHandlerStub) Broadcast(Message)    {}
func (s *clientHandlerStub) Nickname(Nickname)    {}
func (s *clientHandlerStub) DirectMessage(DirectMessage) {
}
func (s *clientHandlerStub) JoinRoom(Switch)          {}
func (s *clientHandlerStub) ListClientsInRoom(Switch) {}
func (s *clientHandlerStub) ListRooms(Redirect)       {}

func TestClientRequiresLoginBeforeChatCommands(t *testing.T) {
	service := &accountServiceStub{user: account.User{ID: "id-1", Username: "alice"}}
	handler := &clientHandlerStub{registerOK: true}
	conn, reader, done := startClientForTest(t, handler, service)

	if response := sendAndRead(t, conn, reader, "PING\n"); response != "ERR authenticate first with REGISTER or LOGIN" {
		t.Fatalf("PING response = %q", response)
	}
	if handler.registerCalls != 0 {
		t.Fatal("unauthenticated client was admitted")
	}

	if response := sendAndRead(t, conn, reader, "QUIT\n"); response != "BYE" {
		t.Fatalf("QUIT response = %q", response)
	}
	<-done
}

func TestClientRegistrationRequiresSeparateLogin(t *testing.T) {
	service := &accountServiceStub{user: account.User{ID: "id-1", Username: "alice"}}
	handler := &clientHandlerStub{registerOK: true}
	conn, reader, done := startClientForTest(t, handler, service)

	if response := sendAndRead(t, conn, reader, "REGISTER Alice correct horse\n"); response != "OK account created; use LOGIN to continue" {
		t.Fatalf("REGISTER response = %q", response)
	}
	if service.registerUser != "Alice" || service.registerPassword != "correct horse" {
		t.Fatalf("REGISTER args = %q/%q", service.registerUser, service.registerPassword)
	}
	if handler.registerCalls != 0 {
		t.Fatal("registration automatically admitted the client")
	}
	if response := sendAndRead(t, conn, reader, "PING\n"); response != "ERR authenticate first with REGISTER or LOGIN" {
		t.Fatalf("pre-login PING response = %q", response)
	}

	if response := sendAndRead(t, conn, reader, "LOGIN Alice correct horse\n"); response != "* Welcome, alice. Use NICK <name> to change it." {
		t.Fatalf("LOGIN welcome = %q", response)
	}
	if response := readResponse(t, reader); response != "OK authenticated as alice" {
		t.Fatalf("LOGIN response = %q", response)
	}
	if service.loginUser != "Alice" || service.loginPassword != "correct horse" {
		t.Fatalf("LOGIN args = %q/%q", service.loginUser, service.loginPassword)
	}
	if handler.registerCalls != 1 || handler.registeredUser.Username != "alice" {
		t.Fatalf("registered user = %#v; calls = %d", handler.registeredUser, handler.registerCalls)
	}
	if response := sendAndRead(t, conn, reader, "PING\n"); response != "PONG" {
		t.Fatalf("authenticated PING response = %q", response)
	}

	if response := sendAndRead(t, conn, reader, "QUIT\n"); response != "BYE" {
		t.Fatalf("QUIT response = %q", response)
	}
	<-done
}

func TestClientLoginHidesCredentialDetails(t *testing.T) {
	service := &accountServiceStub{loginErr: account.ErrInvalidCredentials}
	handler := &clientHandlerStub{registerOK: true}
	conn, reader, done := startClientForTest(t, handler, service)

	if response := sendAndRead(t, conn, reader, "LOGIN missing wrong\n"); response != "ERR invalid username or password" {
		t.Fatalf("LOGIN response = %q", response)
	}
	if handler.registerCalls != 0 {
		t.Fatal("invalid credentials admitted the client")
	}

	if response := sendAndRead(t, conn, reader, "QUIT\n"); response != "BYE" {
		t.Fatalf("QUIT response = %q", response)
	}
	<-done
}

func TestClientRemainsUnauthenticatedWhenAdmissionIsRejected(t *testing.T) {
	service := &accountServiceStub{user: account.User{ID: "id-1", Username: "alice"}}
	handler := &clientHandlerStub{}
	conn, reader, done := startClientForTest(t, handler, service)

	if response := sendAndRead(t, conn, reader, "LOGIN Alice correct horse\n"); response != "ERR account nickname is already in use" {
		t.Fatalf("LOGIN response = %q", response)
	}
	if response := sendAndRead(t, conn, reader, "PING\n"); response != "ERR authenticate first with REGISTER or LOGIN" {
		t.Fatalf("PING response = %q", response)
	}

	if response := sendAndRead(t, conn, reader, "QUIT\n"); response != "BYE" {
		t.Fatalf("QUIT response = %q", response)
	}
	<-done
}

func startClientForTest(
	t *testing.T,
	handler *clientHandlerStub,
	service account.Service,
) (net.Conn, *bufio.Reader, <-chan struct{}) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	done := make(chan struct{})
	cl := New(serverConn, handler, service)
	go cl.WriteLoop()
	go func() {
		cl.Run()
		close(done)
	}()
	t.Cleanup(func() {
		clientConn.Close()
	})
	return clientConn, bufio.NewReader(clientConn), done
}

func sendAndRead(t *testing.T, conn net.Conn, reader *bufio.Reader, input string) string {
	t.Helper()
	if _, err := conn.Write([]byte(input)); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	return readResponse(t, reader)
}

func readResponse(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	response, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString() error = %v", err)
	}
	return strings.TrimSuffix(response, "\n")
}

var _ account.Service = (*accountServiceStub)(nil)
var _ Handler = (*clientHandlerStub)(nil)
