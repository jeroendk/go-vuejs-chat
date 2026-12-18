// Package chat runs the chat: WebSocket connections, rooms and presence.
//
// Every chat event goes over the bus, also on a single instance: a client
// publishes, and every instance (its own included) delivers the event to the
// connections it holds. That keeps one code path for one instance and many.
package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
	"github.com/jeroendk/go-vuejs-chat/internal/bus"
)

// Hub holds the connections of this instance and the rooms they are in.
type Hub struct {
	bus      bus.Bus
	presence bus.Presence
	log      *slog.Logger
	now      func() time.Time

	// presenceMu makes "is this the user's first (or last) connection?" and
	// the presence update one step, so a quick reconnect cannot leave a user
	// marked offline.
	presenceMu sync.Mutex

	mu      sync.Mutex
	clients map[string]map[*Client]struct{} // user ID → connections
	rooms   map[string]map[*Client]struct{} // room ID → member connections
	closing bool

	wg sync.WaitGroup // running Serve calls
}

// NewHub returns a Hub. Call Start before Serve.
func NewHub(b bus.Bus, p bus.Presence, log *slog.Logger) *Hub {
	return &Hub{
		bus:      b,
		presence: p,
		log:      log,
		now:      time.Now,
		clients:  make(map[string]map[*Client]struct{}),
		rooms:    make(map[string]map[*Client]struct{}),
	}
}

// Start subscribes to the bus and delivers its messages until ctx is done.
// It returns once the subscription is active.
func (h *Hub) Start(ctx context.Context) error {
	msgs, err := h.bus.Subscribe(ctx)
	if err != nil {
		return fmt.Errorf("subscribe to bus: %w", err)
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case raw := <-msgs:
				h.deliver(raw)
			}
		}
	}()
	return nil
}

// Serve runs the connection of an authenticated user until it ends.
func (h *Hub) Serve(ctx context.Context, conn *websocket.Conn, user auth.User) {
	conn.SetReadLimit(maxMessageSize)

	c := newClient(h, conn, user)
	if !h.register(ctx, c) {
		conn.Close(websocket.StatusTryAgainLater, "server is shutting down")
		return
	}
	defer h.unregister(c)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() { c.writeLoop(ctx) })
	c.readLoop(ctx)
	cancel()
	wg.Wait()
	conn.CloseNow()
}

// Shutdown closes every connection and waits until they are gone or ctx is
// done. Serve refuses new connections from then on.
func (h *Hub) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	h.closing = true
	for _, conns := range h.clients {
		for c := range conns {
			c.close(websocket.StatusGoingAway, "server is shutting down")
		}
	}
	h.mu.Unlock()

	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Hub) register(ctx context.Context, c *Client) bool {
	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()

	h.mu.Lock()
	if h.closing {
		h.mu.Unlock()
		return false
	}
	h.wg.Add(1)
	conns := h.clients[c.user.ID]
	if conns == nil {
		conns = make(map[*Client]struct{})
		h.clients[c.user.ID] = conns
	}
	first := len(conns) == 0
	conns[c] = struct{}{}
	h.mu.Unlock()

	if first {
		if err := h.presence.Add(ctx, c.user); err != nil {
			h.log.Error("add presence", "user", c.user.ID, "err", err)
		}
	}

	// Queue the list before announcing the user, so it is the first event
	// the browser gets.
	users, err := h.presence.Online(ctx)
	if err != nil {
		h.log.Error("list online users", "err", err)
		users = []auth.User{c.user}
	}
	c.sendEvent(Event{Type: EvtOnlineUsers, Users: users})

	if first {
		h.publish(ctx, busMessage{Type: busBroadcast, Event: &Event{Type: EvtUserJoined, User: &c.user}})
	}
	return true
}

func (h *Hub) unregister(c *Client) {
	defer h.wg.Done()

	// The request context is gone by now; this cleanup must still happen.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	h.presenceMu.Lock()
	defer h.presenceMu.Unlock()

	h.mu.Lock()
	for roomID := range c.rooms {
		h.removeMemberLocked(c, roomID)
	}
	conns := h.clients[c.user.ID]
	delete(conns, c)
	last := len(conns) == 0
	if last {
		delete(h.clients, c.user.ID)
	}
	h.mu.Unlock()

	if !last {
		return
	}
	if err := h.presence.Remove(ctx, c.user.ID); err != nil {
		h.log.Error("remove presence", "user", c.user.ID, "err", err)
	}
	// The user may still be connected to another instance.
	if _, online, err := h.presence.Lookup(ctx, c.user.ID); err == nil && online {
		return
	}
	h.publish(ctx, busMessage{Type: busBroadcast, Event: &Event{Type: EvtUserLeft, User: &c.user}})
}

func (h *Hub) handleCommand(ctx context.Context, c *Client, cmd Command) {
	switch cmd.Type {
	case CmdJoinRoom:
		h.joinPublicRoom(ctx, c, cmd.Room)
	case CmdLeaveRoom:
		h.leaveRoom(ctx, c, cmd.RoomID)
	case CmdStartPrivate:
		h.startPrivate(ctx, c, cmd.UserID)
	case CmdSendMessage:
		h.sendMessage(ctx, c, cmd.RoomID, cmd.Text)
	default:
		c.sendError("Unknown command.")
	}
}

func (h *Hub) joinPublicRoom(ctx context.Context, c *Client, name string) {
	name, ok := cleanRoomName(name)
	if !ok {
		c.sendError("A room name has 1 to 32 letters, digits, spaces, - or _.")
		return
	}
	room := RoomInfo{ID: publicRoomID(name), Name: name}

	h.mu.Lock()
	added := h.addMemberLocked(c, room)
	if !added {
		// Already in it: answer anyway, so the browser opens the room.
		c.sendEvent(Event{Type: EvtRoomJoined, Room: &room})
	}
	h.mu.Unlock()

	if added {
		h.notice(ctx, room.ID, c.user.Name+" joined the room")
	}
}

func (h *Hub) leaveRoom(ctx context.Context, c *Client, roomID string) {
	h.mu.Lock()
	_, member := c.rooms[roomID]
	if member {
		h.removeMemberLocked(c, roomID)
	}
	h.mu.Unlock()

	if member && !isPrivateRoom(roomID) {
		h.notice(ctx, roomID, c.user.Name+" left the room")
	}
}

func (h *Hub) startPrivate(ctx context.Context, c *Client, userID string) {
	if userID == c.user.ID {
		c.sendError("You can't start a private chat with yourself.")
		return
	}
	h.invitePrivate(ctx, c, userID)
}

// invitePrivate puts every connection of c's user and of the other user in
// their private room. It reports false, after telling the browser why, when
// the other user is not online.
func (h *Hub) invitePrivate(ctx context.Context, c *Client, otherID string) bool {
	other, online, err := h.presence.Lookup(ctx, otherID)
	if err != nil {
		h.log.Error("look up user", "user", otherID, "err", err)
		c.sendError("Something went wrong, please try again.")
		return false
	}
	if !online {
		c.sendError("That user is no longer online.")
		return false
	}
	h.publish(ctx, busMessage{
		Type:   busPrivate,
		RoomID: privateRoomID(c.user.ID, other.ID),
		Users:  []auth.User{c.user, other},
	})
	return true
}

func (h *Hub) sendMessage(ctx context.Context, c *Client, roomID, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if utf8.RuneCountInString(text) > maxTextLen {
		c.sendError(fmt.Sprintf("A message has at most %d characters.", maxTextLen))
		return
	}

	if otherID, ok := privatePartner(roomID, c.user.ID); ok && roomID == privateRoomID(c.user.ID, otherID) {
		// The room ID says who may post. Invite both users again first, so
		// the message also reaches a partner who left the room, opened a new
		// tab or reconnected. The bus keeps the order.
		if !h.invitePrivate(ctx, c, otherID) {
			return
		}
	} else {
		h.mu.Lock()
		_, member := c.rooms[roomID]
		h.mu.Unlock()
		if !member {
			c.sendError("You are not in that room.")
			return
		}
	}

	sender := c.user
	h.publishToRoom(ctx, roomID, Event{Type: EvtMessage, Sender: &sender, Text: text})
}

// notice sends a message without a sender to a room.
func (h *Hub) notice(ctx context.Context, roomID, text string) {
	h.publishToRoom(ctx, roomID, Event{Type: EvtMessage, Text: text})
}

func (h *Hub) publishToRoom(ctx context.Context, roomID string, e Event) {
	e.ID = uuid.NewString()
	e.RoomID = roomID
	e.SentAt = h.now().UTC()
	h.publish(ctx, busMessage{Type: busRoom, RoomID: roomID, Event: &e})
}

func (h *Hub) publish(ctx context.Context, m busMessage) {
	data, err := json.Marshal(m)
	if err != nil {
		h.log.Error("encode bus message", "err", err)
		return
	}
	if err := h.bus.Publish(ctx, data); err != nil {
		h.log.Error("publish", "type", m.Type, "err", err)
	}
}

// deliver hands a bus message to the connections on this instance.
func (h *Hub) deliver(raw []byte) {
	var m busMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		h.log.Warn("ignoring invalid bus message", "err", err)
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	switch m.Type {
	case busRoom:
		if m.Event == nil {
			return
		}
		data, err := json.Marshal(m.Event)
		if err != nil {
			return
		}
		for c := range h.rooms[m.RoomID] {
			c.enqueue(data)
		}

	case busBroadcast:
		if m.Event == nil {
			return
		}
		data, err := json.Marshal(m.Event)
		if err != nil {
			return
		}
		for _, conns := range h.clients {
			for c := range conns {
				c.enqueue(data)
			}
		}

	case busPrivate:
		if len(m.Users) != 2 || !isPrivateRoom(m.RoomID) {
			return
		}
		for i, u := range m.Users {
			other := m.Users[1-i]
			room := RoomInfo{ID: m.RoomID, Name: other.Name, Private: true}
			for c := range h.clients[u.ID] {
				h.addMemberLocked(c, room)
			}
		}

	default:
		h.log.Warn("ignoring unknown bus message", "type", m.Type)
	}
}

// addMemberLocked puts c in room and tells the browser, unless c is in it
// already. The room-joined event is queued under h.mu, so it reaches the
// browser before any message of the room.
func (h *Hub) addMemberLocked(c *Client, room RoomInfo) bool {
	if _, ok := c.rooms[room.ID]; ok {
		return false
	}
	members := h.rooms[room.ID]
	if members == nil {
		members = make(map[*Client]struct{})
		h.rooms[room.ID] = members
	}
	members[c] = struct{}{}
	c.rooms[room.ID] = struct{}{}
	c.sendEvent(Event{Type: EvtRoomJoined, Room: &room})
	return true
}

func (h *Hub) removeMemberLocked(c *Client, roomID string) {
	delete(c.rooms, roomID)
	if members := h.rooms[roomID]; members != nil {
		delete(members, c)
		if len(members) == 0 {
			delete(h.rooms, roomID)
		}
	}
}
