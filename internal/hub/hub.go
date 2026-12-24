package hub

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"chat/internal/account"
	"chat/internal/client"
	"chat/internal/fanout"
	"chat/internal/history"
)

const defaultRoomName = history.DefaultRoomName
const maxRoomNameLen = 16
const historyOperationTimeout = 5 * time.Second
const fanoutOperationTimeout = 5 * time.Second

type Event interface {
	isEvent()
}

type joinEvent struct {
	c        *client.Client
	user     account.User
	accepted chan bool
}

type leaveEvent struct {
	c *client.Client
}

type messageEvent struct {
	m client.Message
}

type nickEvent struct {
	n client.Nickname
}

type directMessageEvent struct {
	d client.DirectMessage
}

type joinRoomEvent struct {
	s client.Switch
}

type listClientsEvent struct {
	s client.Switch
}

type listRoomsEvent struct {
	r client.Redirect
}

type roomHistoryEvent struct {
	r client.HistoryRequest
}

type directHistoryEvent struct {
	r client.DirectHistoryRequest
}

type remoteMessageEvent struct {
	message fanout.Event
}

func (joinEvent) isEvent()          {}
func (leaveEvent) isEvent()         {}
func (messageEvent) isEvent()       {}
func (nickEvent) isEvent()          {}
func (directMessageEvent) isEvent() {}
func (joinRoomEvent) isEvent()      {}
func (listClientsEvent) isEvent()   {}
func (listRoomsEvent) isEvent()     {}
func (roomHistoryEvent) isEvent()   {}
func (directHistoryEvent) isEvent() {}
func (remoteMessageEvent) isEvent() {}

type Hub struct {
	clients     map[*client.Client]account.User
	usernames   map[string]*client.Client
	activeUsers map[account.UserID]*client.Client
	events      chan Event
	history     history.Repository
	fanout      fanout.Broker
	rooms       map[string]*Room         // roomName : Room
	clientRoom  map[*client.Client]*Room // client : Room
}

func New(historyRepository history.Repository, fanoutBroker fanout.Broker) *Hub {
	h := &Hub{
		clients:     make(map[*client.Client]account.User),
		usernames:   make(map[string]*client.Client),
		activeUsers: make(map[account.UserID]*client.Client),
		events:      make(chan Event, 16),
		history:     historyRepository,
		fanout:      fanoutBroker,
		rooms:       make(map[string]*Room),
		clientRoom:  make(map[*client.Client]*Room),
	}
	h.rooms[defaultRoomName] = newRoom(defaultRoomName)
	return h
}

type Room struct {
	name    string
	clients map[*client.Client]bool // client : bool
}

func newRoom(name string) *Room {
	return &Room{
		name:    name,
		clients: make(map[*client.Client]bool),
	}
}

func (h *Hub) Register(c *client.Client, user account.User) bool {
	accepted := make(chan bool, 1)
	h.events <- joinEvent{c: c, user: user, accepted: accepted}
	return <-accepted
}
func (h *Hub) Unregister(c *client.Client)                 { h.events <- leaveEvent{c: c} }
func (h *Hub) Broadcast(m client.Message)                  { h.events <- messageEvent{m: m} }
func (h *Hub) Nickname(n client.Nickname)                  { h.events <- nickEvent{n: n} }
func (h *Hub) DirectMessage(d client.DirectMessage)        { h.events <- directMessageEvent{d: d} }
func (h *Hub) JoinRoom(s client.Switch)                    { h.events <- joinRoomEvent{s: s} }
func (h *Hub) ListClientsInRoom(s client.Switch)           { h.events <- listClientsEvent{s: s} }
func (h *Hub) ListRooms(r client.Redirect)                 { h.events <- listRoomsEvent{r: r} }
func (h *Hub) History(r client.HistoryRequest)             { h.events <- roomHistoryEvent{r: r} }
func (h *Hub) DirectHistory(r client.DirectHistoryRequest) { h.events <- directHistoryEvent{r: r} }

func (h *Hub) Run() {
	runDone := make(chan struct{})
	defer close(runDone)
	go func() {
		for message := range h.fanout.Events() {
			select {
			case h.events <- remoteMessageEvent{message: message}:
			case <-runDone:
				return
			}
		}
	}()

	for e := range h.events {
		switch ev := e.(type) {
		case joinEvent:
			_, active := h.activeUsers[ev.user.ID]
			_, usernameTaken := h.usernames[ev.user.Username]
			if ev.user.ID == "" || active || usernameTaken {
				ev.accepted <- false
				continue
			}
			h.clients[ev.c] = ev.user
			h.usernames[ev.user.Username] = ev.c
			h.activeUsers[ev.user.ID] = ev.c
			room := h.rooms[defaultRoomName]
			room.clients[ev.c] = true
			h.clientRoom[ev.c] = room
			ev.c.Send(fmt.Sprintf("* Welcome, %s. Use NICK <name> to update your display name.", formatIdentity(ev.user)))
			line := fmt.Sprintf("* %s joined", formatIdentity(ev.user))
			h.sendToAllExcept(room, ev.c, line)
			log.Printf("Hub: client joined (%d connected)", len(h.clients))
			ev.accepted <- true
		case leaveEvent:
			if user, ok := h.clients[ev.c]; ok {
				line := fmt.Sprintf("* %s left", formatIdentity(user))
				room := h.clientRoom[ev.c]
				delete(h.usernames, user.Username)
				delete(h.clients, ev.c)
				delete(h.activeUsers, user.ID)
				h.removeFromRoom(ev.c, room)
				h.sendToAllExcept(room, ev.c, line)
				log.Printf("Hub: client left (%d connected)", len(h.clients))
			}
			ev.c.Shutdown()
		case messageEvent:
			if user, ok := h.clients[ev.m.From]; ok {
				room := h.clientRoom[ev.m.From]
				if room.name == defaultRoomName {
					ctx, cancel := context.WithTimeout(context.Background(), historyOperationTimeout)
					err := h.history.SaveRoomMessage(ctx, user, ev.m.Text)
					cancel()
					if err != nil {
						log.Printf("Room message persistence failed: %v", err)
						ev.m.From.Send("ERR message could not be saved")
						continue
					}
				}
				line := fmt.Sprintf("%s: %s", formatIdentity(user), ev.m.Text)
				h.sendToAllExcept(room, ev.m.From, line)
				if err := h.publishLiveMessage(fanout.Event{
					Kind:   fanout.RoomMessage,
					Room:   room.name,
					Sender: user,
					Text:   ev.m.Text,
				}); err != nil {
					log.Printf("Room message Redis fanout failed: %v", err)
					ev.m.From.Send("ERR message saved, but cross-server delivery failed")
				}
			}
		case nickEvent:
			user, ok := h.clients[ev.n.User]
			if !ok {
				continue
			}
			user.DisplayName = ev.n.DisplayName
			h.clients[ev.n.User] = user
			ev.n.User.Send(fmt.Sprintf("OK display name is now %s", user.DisplayName))
		case directMessageEvent:
			if user, ok := h.clients[ev.d.From]; ok {
				line := fmt.Sprintf("%s: %s", formatIdentity(user), ev.d.Text)
				username, err := account.NormalizeUsername(strings.TrimPrefix(ev.d.To, "@"))
				if err != nil {
					ev.d.From.Send("ERR unknown recipient")
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), historyOperationTimeout)
				recipientUser, err := h.history.SaveDirectMessage(ctx, user, username, ev.d.Text)
				cancel()
				if errors.Is(err, history.ErrParticipantNotFound) {
					ev.d.From.Send("ERR unknown recipient")
					continue
				}
				if err != nil {
					log.Printf("Direct message persistence failed: %v", err)
					ev.d.From.Send("ERR message could not be saved")
					continue
				}
				if recipient, ok := h.activeUsers[recipientUser.ID]; ok {
					recipient.Send(line)
				}
				if err := h.publishLiveMessage(fanout.Event{
					Kind:        fanout.DirectMessage,
					RecipientID: recipientUser.ID,
					Sender:      user,
					Text:        ev.d.Text,
				}); err != nil {
					log.Printf("Direct message Redis fanout failed: %v", err)
					ev.d.From.Send("ERR message saved, but cross-server delivery failed")
				}
			}
		case joinRoomEvent:
			if user, ok := h.clients[ev.s.User]; ok {
				if err := validateRoomName(ev.s.Room); err != nil {
					ev.s.User.Send("ERR " + err.Error())
					continue
				}
				room, roomFound := h.findRoom(ev.s.Room)
				if roomFound && room == h.clientRoom[ev.s.User] {
					ev.s.User.Send(fmt.Sprintf("ERR Already in Room %s", ev.s.Room))
					continue
				}
				if !roomFound {
					room = newRoom(ev.s.Room)
					h.rooms[strings.ToLower(ev.s.Room)] = room
				}
				oldRoom := h.clientRoom[ev.s.User]
				h.removeFromRoom(ev.s.User, oldRoom)
				left := fmt.Sprintf("* %s left", formatIdentity(user))
				h.sendToAllExcept(oldRoom, ev.s.User, left)
				room.clients[ev.s.User] = true
				h.clientRoom[ev.s.User] = room
				join := fmt.Sprintf("* %s joined", formatIdentity(user))
				h.sendToAllExcept(room, ev.s.User, join)
				ev.s.User.Send(fmt.Sprintf("OK %s joined", room.name))
			}
		case listClientsEvent:
			if _, ok := h.clients[ev.s.User]; ok {
				room := h.clientRoom[ev.s.User]
				clientNames := make([]string, 0, len(room.clients))
				for c := range room.clients {
					if user, ok := h.clients[c]; ok {
						name := formatIdentity(user)
						if c == ev.s.User {
							clientNames = append(clientNames, fmt.Sprintf("* %s", name))
						} else {
							clientNames = append(clientNames, name)
						}
					} else {
						continue
					}
				}
				sort.Strings(clientNames)
				ev.s.User.Send(strings.Join(clientNames, ", "))
			}
		case listRoomsEvent:
			if _, ok := h.clients[ev.r.User]; !ok {
				continue
			}
			roomNames := make([]string, 0, len(h.rooms))
			currentRoomName := h.clientRoom[ev.r.User].name
			for _, r := range h.rooms {
				if r.name == currentRoomName {
					roomNames = append(roomNames, fmt.Sprintf("* %s", currentRoomName))
				} else {
					roomNames = append(roomNames, r.name)
				}
			}
			sort.Strings(roomNames)
			ev.r.User.Send(strings.Join(roomNames, ", "))
		case roomHistoryEvent:
			if _, ok := h.clients[ev.r.User]; !ok {
				continue
			}
			room, inRoom := h.clientRoom[ev.r.User]
			if !inRoom || room.name != defaultRoomName {
				ev.r.User.Send("ERR HISTORY is only available in the lobby")
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), historyOperationTimeout)
			messages, err := h.history.DefaultRoomHistory(ctx, ev.r.Limit)
			cancel()
			if err != nil {
				log.Printf("Room history retrieval failed: %v", err)
				ev.r.User.Send("ERR room history unavailable")
				continue
			}
			h.sendHistory(ev.r.User, "lobby", messages)
		case directHistoryEvent:
			requester, ok := h.clients[ev.r.User]
			if !ok {
				continue
			}
			username, err := account.NormalizeUsername(strings.TrimPrefix(ev.r.Username, "@"))
			if err != nil {
				ev.r.User.Send("ERR invalid username")
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), historyOperationTimeout)
			messages, err := h.history.DirectHistory(ctx, requester.ID, username, ev.r.Limit)
			cancel()
			if errors.Is(err, history.ErrParticipantNotFound) {
				ev.r.User.Send("ERR unknown user")
				continue
			}
			if err != nil {
				log.Printf("Direct message history retrieval failed: %v", err)
				ev.r.User.Send("ERR direct message history unavailable")
				continue
			}
			h.sendHistory(ev.r.User, "DM with @"+username, messages)
		case remoteMessageEvent:
			h.deliverRemoteMessage(ev.message)
		default:
			log.Printf("Hub: unknown event type %T", e)
		}
	}
}

func (h *Hub) publishLiveMessage(message fanout.Event) error {
	ctx, cancel := context.WithTimeout(context.Background(), fanoutOperationTimeout)
	defer cancel()
	return h.fanout.Publish(ctx, message)
}

func (h *Hub) deliverRemoteMessage(message fanout.Event) {
	line := fmt.Sprintf("%s: %s", formatIdentity(message.Sender), message.Text)
	switch message.Kind {
	case fanout.RoomMessage:
		room, ok := h.findRoom(message.Room)
		if !ok {
			return
		}
		for c := range room.clients {
			c.Send(line)
		}
	case fanout.DirectMessage:
		if recipient, ok := h.activeUsers[message.RecipientID]; ok {
			recipient.Send(line)
		}
	default:
		log.Printf("Hub: unknown Redis fanout event kind %q", message.Kind)
	}
}

func (h *Hub) sendHistory(c *client.Client, title string, messages []history.Message) {
	if !c.Send(fmt.Sprintf("* %s history (%d messages)", title, len(messages))) {
		return
	}
	for _, message := range messages {
		line := fmt.Sprintf("%s (@%s): %s", message.SenderDisplayName, message.SenderUsername, message.Text)
		if !c.Send(line) {
			return
		}
	}
	c.Send("* End of history")
}

func (h *Hub) sendToAllExcept(room *Room, skip *client.Client, line string) {
	for c := range room.clients {
		if c == skip {
			continue
		}
		c.Send(line)
	}
}

func formatIdentity(user account.User) string {
	return fmt.Sprintf("%s (@%s)", user.DisplayName, user.Username)
}

func (h *Hub) findRoom(name string) (*Room, bool) {
	room, ok := h.rooms[strings.ToLower(name)]
	if ok {
		return room, true
	}
	return nil, false
}

func validateRoomName(name string) error {
	if name == "" {
		return errors.New("room name cannot be empty")
	}
	if strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return errors.New("room name cannot contain spaces")
	}
	if utf8.RuneCountInString(name) > maxRoomNameLen {
		return fmt.Errorf("room name is too long (max %d)", maxRoomNameLen)
	}
	return nil
}

func (h *Hub) removeFromRoom(c *client.Client, room *Room) {
	delete(room.clients, c)
	delete(h.clientRoom, c)
	if len(room.clients) == 0 && room.name != defaultRoomName {
		delete(h.rooms, strings.ToLower(room.name))
	}
}
