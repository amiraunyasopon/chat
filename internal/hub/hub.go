package hub

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"chat/internal/account"
	"chat/internal/client"
)

const defaultRoomName = "lobby"
const maxRoomNameLen = 16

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

func (joinEvent) isEvent()          {}
func (leaveEvent) isEvent()         {}
func (messageEvent) isEvent()       {}
func (nickEvent) isEvent()          {}
func (directMessageEvent) isEvent() {}
func (joinRoomEvent) isEvent()      {}
func (listClientsEvent) isEvent()   {}
func (listRoomsEvent) isEvent()     {}

type Hub struct {
	clients     map[*client.Client]account.User
	usernames   map[string]*client.Client
	activeUsers map[account.UserID]*client.Client
	events      chan Event
	rooms       map[string]*Room         // roomName : Room
	clientRoom  map[*client.Client]*Room // client : Room
}

func New() *Hub {
	h := &Hub{
		clients:     make(map[*client.Client]account.User),
		usernames:   make(map[string]*client.Client),
		activeUsers: make(map[account.UserID]*client.Client),
		events:      make(chan Event, 16),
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
func (h *Hub) Unregister(c *client.Client)          { h.events <- leaveEvent{c: c} }
func (h *Hub) Broadcast(m client.Message)           { h.events <- messageEvent{m: m} }
func (h *Hub) Nickname(n client.Nickname)           { h.events <- nickEvent{n: n} }
func (h *Hub) DirectMessage(d client.DirectMessage) { h.events <- directMessageEvent{d: d} }
func (h *Hub) JoinRoom(s client.Switch)             { h.events <- joinRoomEvent{s: s} }
func (h *Hub) ListClientsInRoom(s client.Switch)    { h.events <- listClientsEvent{s: s} }
func (h *Hub) ListRooms(r client.Redirect)          { h.events <- listRoomsEvent{r: r} }

func (h *Hub) Run() {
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
				line := fmt.Sprintf("%s: %s", formatIdentity(user), ev.m.Text)
				h.sendToAllExcept(room, ev.m.From, line)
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
				recipient, ok := h.findUsername(ev.d.To)
				if !ok {
					ev.d.From.Send("ERR unknown recipient")
					continue
				}
				recipient.Send(line)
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
		default:
			log.Printf("Hub: unknown event type %T", e)
		}
	}
}

func (h *Hub) sendToAllExcept(room *Room, skip *client.Client, line string) {
	for c := range room.clients {
		if c == skip {
			continue
		}
		c.Send(line)
	}
}

func (h *Hub) findUsername(username string) (*client.Client, bool) {
	normalized, err := account.NormalizeUsername(strings.TrimPrefix(username, "@"))
	if err != nil {
		return nil, false
	}
	user, ok := h.usernames[normalized]
	return user, ok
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
