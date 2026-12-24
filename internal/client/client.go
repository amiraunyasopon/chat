package client

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"chat/internal/account"
	"chat/internal/protocol"
	"chat/internal/ratelimit"
)

const outBuffer = 128
const idleTimeout = 10 * time.Minute

var errLineTooLong = errors.New("input line exceeds limit")

type Message struct {
	From *Client
	Text string
}

type Nickname struct {
	User        *Client
	DisplayName string
}

type DirectMessage struct {
	From *Client
	To   string
	Text string
}

type Switch struct {
	User *Client
	Room string
}

type Redirect struct {
	User *Client
}

type HistoryRequest struct {
	User  *Client
	Limit int
}

type DirectHistoryRequest struct {
	User     *Client
	Username string
	Limit    int
}

type Handler interface {
	Register(*Client, account.User) bool
	Unregister(*Client)
	Broadcast(Message)
	Nickname(Nickname)
	DirectMessage(DirectMessage)
	JoinRoom(Switch)
	ListClientsInRoom(Switch)
	ListRooms(Redirect)
	History(HistoryRequest)
	DirectHistory(DirectHistoryRequest)
}

type Client struct {
	Conn           net.Conn
	out            chan string
	handler        Handler
	accounts       account.Service
	user           account.User
	remoteIP       string
	authAttempts   *ratelimit.AuthAttemptLimiter
	commandLimiter *rate.Limiter
	messageLimiter *rate.Limiter
	authenticated  bool
}

func New(
	conn net.Conn,
	handler Handler,
	accounts account.Service,
	remoteIP string,
	authAttempts *ratelimit.AuthAttemptLimiter,
) *Client {
	return &Client{
		Conn:           conn,
		out:            make(chan string, outBuffer),
		handler:        handler,
		accounts:       accounts,
		remoteIP:       remoteIP,
		authAttempts:   authAttempts,
		commandLimiter: rate.NewLimiter(rate.Limit(5), 10),
		messageLimiter: rate.NewLimiter(rate.Limit(1), 5),
	}
}

func (c *Client) Send(line string) bool {
	select {
	case c.out <- line:
		return true
	default:
		log.Printf("Client %s too slow, disconnecting", c.Conn.RemoteAddr())
		c.Conn.Close()
		return false
	}
}

func (c *Client) Shutdown() {
	close(c.out)
}

func (c *Client) WriteLoop() {
	defer c.Conn.Close()
	for line := range c.out {
		c.Conn.SetWriteDeadline(time.Now().Add(idleTimeout))

		if _, err := fmt.Fprintln(c.Conn, line); err != nil {
			log.Printf("Write error: %v", err)
			return
		}
	}
}

func (c *Client) Run() {
	defer c.handler.Unregister(c)
	log.Println("Client connected:", c.Conn.RemoteAddr())

	reader := bufio.NewReader(c.Conn)
	for {
		c.Conn.SetReadDeadline(time.Now().Add(idleTimeout))

		message, err := readProtocolLine(reader)
		if err != nil {
			if errors.Is(err, errLineTooLong) {
				c.Send(fmt.Sprintf("ERR input exceeds %d characters", protocol.MaxLineChars))
				log.Printf("Input line too long from %s", c.Conn.RemoteAddr())
			} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				log.Println("Client idle timeout:", c.Conn.RemoteAddr())
			} else if err == io.EOF {
				log.Println("Client disconnected:", c.Conn.RemoteAddr())
			} else {
				log.Printf("Read error: %v", err)
			}
			return
		}

		if !c.commandLimiter.Allow() {
			c.Send("ERR command rate exceeded")
			return // disconnect this client after exceeding the command limit
		}

		cmd, ok := protocol.ParseCommand(message)
		if !ok {
			continue
		}

		if cmd.Name == "MSG" || cmd.Name == "DM" {
			if !c.messageLimiter.Allow() {
				c.Send("ERR message rate exceeded")
				continue
			}
		}

		if !c.authenticated {
			switch cmd.Name {
			case "REGISTER":
				c.register(cmd.Args)
			case "LOGIN":
				c.login(cmd.Args)
			case "QUIT":
				c.Send("BYE")
				return
			default:
				c.Send("ERR authenticate first with REGISTER or LOGIN")
			}
			continue
		}

		switch cmd.Name {
		case "REGISTER", "LOGIN":
			c.Send("ERR already authenticated")
		case "PING":
			c.Send("PONG")
		case "ECHO":
			if cmd.Args == "" {
				c.Send("ERR usage: ECHO <text>")
			} else {
				c.Send("OK " + cmd.Args)
			}
		case "MSG":
			if cmd.Args == "" {
				c.Send("ERR usage: MSG <text>")
			} else {
				c.handler.Broadcast(Message{From: c, Text: cmd.Args})
			}
		case "NICK":
			if cmd.Args == "" {
				c.Send("ERR usage: NICK <text>")
			} else {
				c.updateDisplayName(cmd.Args)
			}
		case "DM":
			if cmd.Args == "" {
				c.Send("ERR usage: DM <user> <text>")
			} else {
				if dm, ok := protocol.ParseDM(cmd.Args); ok {
					c.handler.DirectMessage(DirectMessage{From: c, To: dm.To, Text: dm.Message})
				} else {
					c.Send("ERR usage: DM <user> <text>")
				}
			}
		case "HISTORY":
			limit, ok := protocol.ParseHistory(cmd.Args)
			if !ok {
				c.Send("ERR usage: HISTORY [limit 1-100]")
			} else {
				c.handler.History(HistoryRequest{User: c, Limit: limit})
			}
		case "DMHISTORY":
			request, ok := protocol.ParseDMHistory(cmd.Args)
			if !ok {
				c.Send("ERR usage: DMHISTORY <username> [limit 1-100]")
			} else {
				c.handler.DirectHistory(DirectHistoryRequest{
					User:     c,
					Username: request.Username,
					Limit:    request.Limit,
				})
			}
		case "JOIN":
			if cmd.Args == "" {
				c.Send("ERR usage: JOIN <room>")
			} else {
				c.handler.JoinRoom(Switch{User: c, Room: cmd.Args})
			}
		case "LEAVE":
			if cmd.Args != "" {
				c.Send("ERR usage: LEAVE")
			} else {
				c.handler.JoinRoom(Switch{User: c, Room: "lobby"})
			}
		case "WHO":
			if cmd.Args != "" {
				c.Send("ERR usage: WHO")
			} else {
				c.handler.ListClientsInRoom(Switch{User: c, Room: cmd.Args})
			}
		case "ROOMS":
			if cmd.Args != "" {
				c.Send("ERR usage: ROOMS")
			} else {
				c.handler.ListRooms(Redirect{User: c})
			}
		case "QUIT":
			c.Send("BYE")
			return
		default:
			c.Send(fmt.Sprintf("ERR unknown command %q", cmd.Name))
		}
	}
}

func (c *Client) register(args string) {
	username, password, ok := parseCredentials(args)
	if !ok {
		c.Send("ERR usage: REGISTER <username> <password>")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := c.accounts.Register(ctx, username, password)
	switch {
	case errors.Is(err, account.ErrInvalidUsername), errors.Is(err, account.ErrInvalidPassword):
		c.Send("ERR " + err.Error())
	case errors.Is(err, account.ErrUsernameTaken):
		c.Send("ERR username already taken")
	case err != nil:
		log.Printf("Account registration failed: %v", err)
		c.Send("ERR registration failed")
	default:
		c.Send("OK account created; use LOGIN to continue")
	}
}

func (c *Client) login(args string) {
	username, password, ok := parseCredentials(args)
	if !ok {
		c.Send("ERR usage: LOGIN <username> <password>")
		return
	}
	if !c.allowLoginAttempt() {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	user, err := c.accounts.Login(ctx, username, password)
	if errors.Is(err, account.ErrInvalidCredentials) {
		c.Send("ERR invalid username or password")
		return
	}
	if err != nil {
		log.Printf("Account login failed: %v", err)
		c.Send("ERR login failed")
		return
	}
	c.authAttempts.Success(c.remoteIP)

	if !c.handler.Register(c, user) {
		c.Send("ERR account already connected or username unavailable")
		return
	}
	c.authenticated = true
	c.user = user
	c.Send("OK authenticated as " + user.Username)
}

func (c *Client) updateDisplayName(displayName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	user, err := c.accounts.UpdateDisplayName(ctx, c.user.ID, displayName)
	if errors.Is(err, account.ErrInvalidDisplayName) {
		c.Send("ERR " + err.Error())
		return
	}
	if err != nil {
		log.Printf("Display name update failed: %v", err)
		c.Send("ERR display name update failed")
		return
	}

	c.user = user
	c.handler.Nickname(Nickname{User: c, DisplayName: user.DisplayName})
}

func (c *Client) allowLoginAttempt() bool {
	if c.authAttempts.Allow(c.remoteIP) {
		return true
	}
	c.Send("ERR login temporarily locked for this IP; try again later")
	return false
}

func parseCredentials(args string) (string, string, bool) {
	args = strings.TrimSpace(args)
	separator := strings.IndexFunc(args, unicode.IsSpace)
	if separator <= 0 {
		return "", "", false
	}

	username := args[:separator]
	password := strings.TrimSpace(args[separator:])
	return username, password, password != ""
}

func readProtocolLine(reader *bufio.Reader) (string, error) {
	line := make([]byte, 0, protocol.MaxLineBytes)
	for {
		fragment, err := reader.ReadSlice('\n')
		terminated := len(fragment) > 0 && fragment[len(fragment)-1] == '\n'
		if terminated {
			fragment = fragment[:len(fragment)-1]
			if len(fragment) > 0 && fragment[len(fragment)-1] == '\r' {
				fragment = fragment[:len(fragment)-1]
			}
		}

		if len(line)+len(fragment) > protocol.MaxLineBytes {
			return "", errLineTooLong
		}
		line = append(line, fragment...)

		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return "", err
		}
		if utf8.RuneCount(line) > protocol.MaxLineChars {
			return "", errLineTooLong
		}
		return string(line), nil
	}
}
