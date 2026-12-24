package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/account"
	"chat/internal/ratelimit"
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
	return s.normalizedUser(), s.registerErr
}

func (s *accountServiceStub) Login(_ context.Context, username, password string) (account.User, error) {
	s.loginUser = username
	s.loginPassword = password
	return s.normalizedUser(), s.loginErr
}

func (s *accountServiceStub) UpdateDisplayName(_ context.Context, userID account.UserID, displayName string) (account.User, error) {
	if s.user.ID != userID {
		return account.User{}, account.ErrAccountNotFound
	}
	s.user.DisplayName = strings.TrimSpace(displayName)
	return s.user, nil
}

func (s *accountServiceStub) normalizedUser() account.User {
	if s.user.DisplayName == "" {
		s.user.DisplayName = s.user.Username
	}
	return s.user
}

type clientHandlerStub struct {
	registeredUser account.User
	registerCalls  int
	registerOK     bool
	roomHistory    []HistoryRequest
	directHistory  []DirectHistoryRequest
}

func (s *clientHandlerStub) Register(c *Client, user account.User) bool {
	s.registeredUser = user
	s.registerCalls++
	if s.registerOK {
		c.Send(fmt.Sprintf("* Welcome, %s (@%s). Use NICK <name> to update your display name.", user.DisplayName, user.Username))
	}
	return s.registerOK
}

func (s *clientHandlerStub) Unregister(c *Client) { c.Shutdown() }
func (s *clientHandlerStub) Broadcast(Message)    {}
func (s *clientHandlerStub) Nickname(n Nickname) {
	n.User.Send(fmt.Sprintf("OK display name is now %s", n.DisplayName))
}
func (s *clientHandlerStub) DirectMessage(DirectMessage) {
}
func (s *clientHandlerStub) JoinRoom(Switch)          {}
func (s *clientHandlerStub) ListClientsInRoom(Switch) {}
func (s *clientHandlerStub) ListRooms(Redirect)       {}
func (s *clientHandlerStub) History(request HistoryRequest) {
	s.roomHistory = append(s.roomHistory, request)
}
func (s *clientHandlerStub) DirectHistory(request DirectHistoryRequest) {
	s.directHistory = append(s.directHistory, request)
}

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

func TestTLSChatAuthenticationFlow(t *testing.T) {
	service := &accountServiceStub{user: account.User{ID: "id-1", Username: "alice"}}
	handler := &clientHandlerStub{registerOK: true}
	conn, reader, done := startTLSClientForTest(t, handler, service)

	if response := sendAndRead(t, conn, reader, "PING\n"); response != "ERR authenticate first with REGISTER or LOGIN" {
		t.Fatalf("pre-login PING response = %q", response)
	}
	if response := sendAndRead(t, conn, reader, "LOGIN Alice correct horse battery\n"); response != "* Welcome, alice (@alice). Use NICK <name> to update your display name." {
		t.Fatalf("LOGIN welcome = %q", response)
	}
	if response := readResponse(t, reader); response != "OK authenticated as alice" {
		t.Fatalf("LOGIN response = %q", response)
	}
	if response := sendAndRead(t, conn, reader, "PING\n"); response != "PONG" {
		t.Fatalf("authenticated PING response = %q", response)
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

	if response := sendAndRead(t, conn, reader, "LOGIN Alice correct horse\n"); response != "* Welcome, alice (@alice). Use NICK <name> to update your display name." {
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
	if response := sendAndRead(t, conn, reader, "NICK Alice Example\n"); response != "OK display name is now Alice Example" {
		t.Fatalf("NICK response = %q", response)
	}
	if service.user.DisplayName != "Alice Example" {
		t.Fatalf("updated display name = %q", service.user.DisplayName)
	}

	if response := sendAndRead(t, conn, reader, "QUIT\n"); response != "BYE" {
		t.Fatalf("QUIT response = %q", response)
	}
	<-done
}

func TestClientHistoryCommandsDispatchParsedRequests(t *testing.T) {
	service := &accountServiceStub{user: account.User{ID: "id-1", Username: "alice"}}
	handler := &clientHandlerStub{registerOK: true}
	conn, reader, done := startClientForTest(t, handler, service)

	if response := sendAndRead(t, conn, reader, "LOGIN Alice correct horse\n"); response != "* Welcome, alice (@alice). Use NICK <name> to update your display name." {
		t.Fatalf("LOGIN welcome = %q", response)
	}
	if response := readResponse(t, reader); response != "OK authenticated as alice" {
		t.Fatalf("LOGIN response = %q", response)
	}
	if _, err := conn.Write([]byte("HISTORY 25\nDMHISTORY @bob 40\nPING\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if response := readResponse(t, reader); response != "PONG" {
		t.Fatalf("PING response = %q", response)
	}
	if len(handler.roomHistory) != 1 || handler.roomHistory[0].Limit != 25 || handler.roomHistory[0].User == nil {
		t.Fatalf("room history requests = %#v", handler.roomHistory)
	}
	if len(handler.directHistory) != 1 ||
		handler.directHistory[0].Username != "@bob" ||
		handler.directHistory[0].Limit != 40 ||
		handler.directHistory[0].User == nil {
		t.Fatalf("direct history requests = %#v", handler.directHistory)
	}
	if response := sendAndRead(t, conn, reader, "HISTORY 0\n"); response != "ERR usage: HISTORY [limit 1-100]" {
		t.Fatalf("invalid HISTORY response = %q", response)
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

	if response := sendAndRead(t, conn, reader, "LOGIN Alice correct horse\n"); response != "ERR account already connected or username unavailable" {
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

func TestClientSharesAuthenticationAttemptsAcrossConnections(t *testing.T) {
	limiter := ratelimit.NewAuthAttemptLimiter()
	service := &accountServiceStub{loginErr: account.ErrInvalidCredentials}
	conn1, reader1, done1 := startClientWithLimiter(t, &clientHandlerStub{}, service, "192.0.2.51", limiter)
	conn2, reader2, done2 := startClientWithLimiter(t, &clientHandlerStub{}, service, "192.0.2.51", limiter)

	for attempt := 0; attempt < 5; attempt++ {
		conn, reader := conn1, reader1
		if attempt%2 != 0 {
			conn, reader = conn2, reader2
		}
		if response := sendAndRead(t, conn, reader, "LOGIN alice wrong-password\n"); response != "ERR invalid username or password" {
			t.Fatalf("login attempt %d response = %q", attempt+1, response)
		}
	}
	if response := sendAndRead(t, conn2, reader2, "LOGIN alice wrong-password\n"); response != "ERR login temporarily locked for this IP; try again later" {
		t.Fatalf("sixth IP-wide attempt response = %q", response)
	}

	if response := sendAndRead(t, conn1, reader1, "QUIT\n"); response != "BYE" {
		t.Fatalf("first QUIT response = %q", response)
	}
	if response := sendAndRead(t, conn2, reader2, "QUIT\n"); response != "BYE" {
		t.Fatalf("second QUIT response = %q", response)
	}
	<-done1
	<-done2
}

func TestClientSuccessfulLoginResetsSharedAttemptLimit(t *testing.T) {
	limiter := ratelimit.NewAuthAttemptLimiter()
	service := &accountServiceStub{
		loginErr: account.ErrInvalidCredentials,
		user:     account.User{ID: "id-1", Username: "alice"},
	}
	conn1, reader1, done1 := startClientWithLimiter(t, &clientHandlerStub{registerOK: true}, service, "192.0.2.52", limiter)

	for attempt := 0; attempt < 4; attempt++ {
		if response := sendAndRead(t, conn1, reader1, "LOGIN alice wrong-password\n"); response != "ERR invalid username or password" {
			t.Fatalf("failed login attempt %d response = %q", attempt+1, response)
		}
	}
	service.loginErr = nil
	if response := sendAndRead(t, conn1, reader1, "LOGIN alice correct-password\n"); response != "* Welcome, alice (@alice). Use NICK <name> to update your display name." {
		t.Fatalf("successful LOGIN welcome = %q", response)
	}
	if response := readResponse(t, reader1); response != "OK authenticated as alice" {
		t.Fatalf("successful LOGIN response = %q", response)
	}
	if response := sendAndRead(t, conn1, reader1, "QUIT\n"); response != "BYE" {
		t.Fatalf("first QUIT response = %q", response)
	}
	<-done1

	service.loginErr = account.ErrInvalidCredentials
	conn2, reader2, done2 := startClientWithLimiter(t, &clientHandlerStub{}, service, "192.0.2.52", limiter)
	for attempt := 0; attempt < 5; attempt++ {
		if response := sendAndRead(t, conn2, reader2, "LOGIN alice wrong-password\n"); response != "ERR invalid username or password" {
			t.Fatalf("attempt %d after successful login response = %q", attempt+1, response)
		}
	}
	if response := sendAndRead(t, conn2, reader2, "LOGIN alice wrong-password\n"); response != "ERR login temporarily locked for this IP; try again later" {
		t.Fatalf("attempt after reset limit response = %q", response)
	}
	if response := sendAndRead(t, conn2, reader2, "QUIT\n"); response != "BYE" {
		t.Fatalf("second QUIT response = %q", response)
	}
	<-done2
}

func startClientForTest(
	t *testing.T,
	handler *clientHandlerStub,
	service account.Service,
) (net.Conn, *bufio.Reader, <-chan struct{}) {
	t.Helper()
	return startClientWithLimiter(t, handler, service, "192.0.2.50", ratelimit.NewAuthAttemptLimiter())
}

func startClientWithLimiter(
	t *testing.T,
	handler *clientHandlerStub,
	service account.Service,
	remoteIP string,
	authAttempts *ratelimit.AuthAttemptLimiter,
) (net.Conn, *bufio.Reader, <-chan struct{}) {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	done := make(chan struct{})
	cl := New(serverConn, handler, service, remoteIP, authAttempts)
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

func startTLSClientForTest(
	t *testing.T,
	handler *clientHandlerStub,
	service account.Service,
) (net.Conn, *bufio.Reader, <-chan struct{}) {
	t.Helper()
	certificateServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	certificate := certificateServer.TLS.Certificates[0]
	clientTLSConfig := certificateServer.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	certificateServer.Close()
	clientTLSConfig.ServerName = "127.0.0.1"

	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}})
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}

	done := make(chan struct{})
	go func() {
		serverConn, err := listener.Accept()
		if err != nil {
			close(done)
			return
		}
		ip, _, _ := net.SplitHostPort(serverConn.RemoteAddr().String())
		cl := New(serverConn, handler, service, ip, ratelimit.NewAuthAttemptLimiter())
		go cl.WriteLoop()
		cl.Run()
		close(done)
	}()

	clientConn, err := tls.Dial("tcp", listener.Addr().String(), clientTLSConfig)
	if err != nil {
		listener.Close()
		t.Fatalf("TLS Dial() error = %v", err)
	}
	t.Cleanup(func() {
		listener.Close()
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
