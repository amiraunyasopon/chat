package client

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"chat/internal/protocol"
)

const outBuffer = 16
const idleTimeout = 10 * time.Minute

var errLineTooLong = errors.New("input line exceeds limit")

type Message struct {
	From *Client
	Text string
}

type Nickname struct {
	User     *Client
	Nickname string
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

type Handler interface {
	Unregister(*Client)
	Broadcast(Message)
	Nickname(Nickname)
	DirectMessage(DirectMessage)
	JoinRoom(Switch)
	ListClientsInRoom(Switch)
	ListRooms(Redirect)
}

type Client struct {
	Conn           net.Conn
	out            chan string
	handler        Handler
	commandLimiter *rate.Limiter
	messageLimiter *rate.Limiter
}

func New(conn net.Conn, handler Handler) *Client {
	return &Client{
		Conn:           conn,
		out:            make(chan string, outBuffer),
		handler:        handler,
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

		switch cmd.Name {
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
				c.handler.Nickname(Nickname{User: c, Nickname: cmd.Args})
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
