package chat

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
	"github.com/jeroendk/go-vuejs-chat/internal/bus"
)

var (
	ada   = auth.User{ID: "id-ada", Name: "Ada"}
	grace = auth.User{ID: "id-grace", Name: "Grace"}
	alan  = auth.User{ID: "id-alan", Name: "Alan", Guest: true}
)

// instance is one chat server for tests; the user comes from the query
// string instead of a session cookie.
type instance struct {
	hub *Hub
	srv *httptest.Server
}

func newInstance(t *testing.T, b bus.Bus, p bus.Presence) *instance {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := NewHub(b, p, log)

	ctx, cancel := context.WithCancel(context.Background())
	if err := hub.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		user := auth.User{ID: q.Get("id"), Name: q.Get("name"), Guest: q.Get("guest") == "true"}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		hub.Serve(r.Context(), conn, user)
	}))
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		if err := hub.Shutdown(sctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		srv.Close()
		cancel()
	})
	return &instance{hub: hub, srv: srv}
}

func newSingleInstance(t *testing.T) *instance {
	return newInstance(t, bus.NewMemoryBus(), bus.NewMemoryPresence())
}

// testConn is a browser connection. A goroutine reads its events, so a
// test can wait for an event without a read timeout (which would close the
// connection) and the connection always answers pings and close frames.
type testConn struct {
	t      *testing.T
	conn   *websocket.Conn
	events chan Event
	ended  chan error
}

func newTestConn(t *testing.T, conn *websocket.Conn) *testConn {
	c := &testConn{t: t, conn: conn, events: make(chan Event, 100), ended: make(chan error, 1)}
	go func() {
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				c.ended <- err
				return
			}
			var e Event
			if err := json.Unmarshal(data, &e); err != nil {
				c.ended <- err
				return
			}
			c.events <- e
		}
	}()
	t.Cleanup(func() { conn.CloseNow() })
	return c
}

func (in *instance) dial(t *testing.T, u auth.User) *testConn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(in.srv.URL, "http") + "/?id=" + u.ID + "&name=" + u.Name
	if u.Guest {
		url += "&guest=true"
	}
	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return newTestConn(t, conn)
}

func (in *instance) connect(t *testing.T, u auth.User) *testConn {
	t.Helper()
	c := in.dial(t, u)
	c.expect(EvtOnlineUsers)
	return c
}

func (c *testConn) send(cmd Command) {
	c.t.Helper()
	data, _ := json.Marshal(cmd)
	if err := c.conn.Write(c.t.Context(), websocket.MessageText, data); err != nil {
		c.t.Fatal(err)
	}
}

// read returns the next event, or fails the test after a timeout.
func (c *testConn) read() Event {
	c.t.Helper()
	select {
	case e := <-c.events:
		return e
	case err := <-c.ended:
		c.t.Fatalf("connection ended: %v", err)
	case <-time.After(2 * time.Second):
		c.t.Fatal("no event received")
	}
	return Event{}
}

func isPresence(e Event) bool {
	return e.Type == EvtUserJoined || e.Type == EvtUserLeft
}

// expect skips presence events and returns the next event of type typ.
func (c *testConn) expect(typ string) Event {
	c.t.Helper()
	for {
		e := c.read()
		if e.Type == typ {
			return e
		}
		if !isPresence(e) {
			c.t.Fatalf("got %s event %+v, want %s", e.Type, e, typ)
		}
	}
}

// expectPresence skips other presence events and returns once typ arrives
// for user.
func (c *testConn) expectPresence(typ string, user auth.User) {
	c.t.Helper()
	for {
		e := c.read()
		if !isPresence(e) {
			c.t.Fatalf("got %s event %+v, want %s %s", e.Type, e, typ, user.Name)
		}
		if e.Type == typ && *e.User == user {
			return
		}
	}
}

// expectNothing checks that no event other than presence arrives shortly.
func (c *testConn) expectNothing() {
	c.t.Helper()
	timeout := time.After(200 * time.Millisecond)
	for {
		select {
		case e := <-c.events:
			if !isPresence(e) {
				c.t.Fatalf("unexpected event: %+v", e)
			}
		case <-timeout:
			return
		}
	}
}

func (c *testConn) joinRoom(name string) RoomInfo {
	c.t.Helper()
	c.send(Command{Type: CmdJoinRoom, Room: name})
	e := c.expect(EvtRoomJoined)
	c.expect(EvtMessage) // "<name> joined the room"
	return *e.Room
}

func TestOnlineUsersOnConnect(t *testing.T) {
	in := newSingleInstance(t)
	in.connect(t, ada)

	e := in.dial(t, grace).read()
	if e.Type != EvtOnlineUsers {
		t.Fatalf("first event = %s, want %s", e.Type, EvtOnlineUsers)
	}
	var got []string
	for _, u := range e.Users {
		got = append(got, u.Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"Ada", "Grace"}) {
		t.Errorf("online users = %v", got)
	}
}

func TestPresenceEvents(t *testing.T) {
	in := newSingleInstance(t)
	a := in.connect(t, ada)

	g1 := in.connect(t, grace)
	a.expectPresence(EvtUserJoined, grace)

	// A second tab of Grace: no new join, and no leave when one tab closes.
	g2 := in.connect(t, grace)
	g1.conn.Close(websocket.StatusNormalClosure, "")
	a.expectNothing()

	g2.conn.Close(websocket.StatusNormalClosure, "")
	a.expectPresence(EvtUserLeft, grace)
}

func TestPublicRoom(t *testing.T) {
	in := newSingleInstance(t)
	a := in.connect(t, ada)
	g := in.connect(t, grace)

	room := a.joinRoom("  Go   Gophers ")
	if room.ID != "room:go gophers" || room.Name != "Go Gophers" || room.Private {
		t.Errorf("room = %+v", room)
	}

	// Case does not matter: Grace joins the same room.
	g.send(Command{Type: CmdJoinRoom, Room: "go gophers"})
	if e := g.expect(EvtRoomJoined); e.Room.ID != room.ID {
		t.Errorf("Grace joined %s, want %s", e.Room.ID, room.ID)
	}
	for _, c := range []*testConn{a, g} {
		if e := c.expect(EvtMessage); e.Sender != nil || e.Text != "Grace joined the room" {
			t.Errorf("notice = %+v", e)
		}
	}

	g.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: "  hello  "})
	for _, c := range []*testConn{a, g} {
		e := c.expect(EvtMessage)
		if e.Text != "hello" || e.Sender == nil || *e.Sender != grace || e.RoomID != room.ID || e.ID == "" || e.SentAt.IsZero() {
			t.Errorf("message = %+v", e)
		}
	}

	// Joining again only answers with the room, without a notice.
	g.send(Command{Type: CmdJoinRoom, Room: "Go Gophers"})
	if e := g.expect(EvtRoomJoined); e.Room.ID != room.ID {
		t.Errorf("rejoin answered with %+v", e.Room)
	}
	g.expectNothing()
	a.expectNothing()

	g.send(Command{Type: CmdLeaveRoom, RoomID: room.ID})
	if e := a.expect(EvtMessage); e.Text != "Grace left the room" {
		t.Errorf("notice = %+v", e)
	}
	a.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: "still there?"})
	a.expect(EvtMessage)
	g.expectNothing()
}

func TestRoomRules(t *testing.T) {
	in := newSingleInstance(t)
	a := in.connect(t, ada)

	for _, name := range []string{"", "   ", "dm:id-ada:id-grace", "<script>", strings.Repeat("x", 33)} {
		a.send(Command{Type: CmdJoinRoom, Room: name})
		if e := a.expect(EvtError); e.Error == "" {
			t.Errorf("join %q: no error message", name)
		}
	}

	a.send(Command{Type: CmdSendMessage, RoomID: "room:elsewhere", Text: "hi"})
	a.expect(EvtError)

	room := a.joinRoom("general")
	a.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: strings.Repeat("x", maxTextLen+1)})
	a.expect(EvtError)
	a.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: "   "})
	a.expectNothing()

	a.send(Command{Type: "launch-rockets"})
	a.expect(EvtError)
}

func TestPrivateChat(t *testing.T) {
	in := newSingleInstance(t)
	a := in.connect(t, ada)
	g := in.connect(t, grace)
	al := in.connect(t, alan)

	a.send(Command{Type: CmdStartPrivate, UserID: grace.ID})
	ra := a.expect(EvtRoomJoined).Room
	rg := g.expect(EvtRoomJoined).Room
	if ra.ID != rg.ID || !ra.Private || ra.Name != "Grace" || rg.Name != "Ada" {
		t.Fatalf("rooms: Ada sees %+v, Grace sees %+v", ra, rg)
	}

	// Starting it from the other side reuses the room.
	g.send(Command{Type: CmdStartPrivate, UserID: ada.ID})
	g.expectNothing()
	a.expectNothing()

	g.send(Command{Type: CmdSendMessage, RoomID: ra.ID, Text: "psst"})
	if e := a.expect(EvtMessage); e.Text != "psst" {
		t.Errorf("Ada got %+v", e)
	}
	g.expect(EvtMessage)

	// Alan is not in the room and cannot post to it, even knowing its ID.
	al.send(Command{Type: CmdSendMessage, RoomID: ra.ID, Text: "hi"})
	al.expect(EvtError)
	a.expectNothing()
	al.send(Command{Type: CmdJoinRoom, Room: ra.ID})
	al.expect(EvtError)

	al.send(Command{Type: CmdStartPrivate, UserID: alan.ID})
	al.expect(EvtError)
	al.send(Command{Type: CmdStartPrivate, UserID: "nobody"})
	al.expect(EvtError)
}

// A private message reaches the partner even after they left the room, and
// reaches every one of their connections.
func TestPrivateChatRejoins(t *testing.T) {
	in := newSingleInstance(t)
	a := in.connect(t, ada)
	g1 := in.connect(t, grace)

	a.send(Command{Type: CmdStartPrivate, UserID: grace.ID})
	room := a.expect(EvtRoomJoined).Room
	g1.expect(EvtRoomJoined)

	g1.send(Command{Type: CmdLeaveRoom, RoomID: room.ID})
	g1.expectNothing()
	a.expectNothing() // no "left the room" notice in a private chat
	g2 := in.connect(t, grace)

	a.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: "come back"})
	for _, g := range []*testConn{g1, g2} {
		if e := g.expect(EvtRoomJoined); e.Room.ID != room.ID || e.Room.Name != "Ada" {
			t.Errorf("room = %+v", e.Room)
		}
		if e := g.expect(EvtMessage); e.Text != "come back" {
			t.Errorf("message = %+v", e)
		}
	}
	a.expect(EvtMessage)

	// Only the canonical ID counts.
	a.send(Command{Type: CmdSendMessage, RoomID: "dm:" + grace.ID + ":" + ada.ID, Text: "x"})
	a.expect(EvtError)

	// Once Grace is gone, messages to her fail visibly.
	g1.conn.Close(websocket.StatusNormalClosure, "")
	g2.conn.Close(websocket.StatusNormalClosure, "")
	a.expectPresence(EvtUserLeft, grace)
	a.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: "hello?"})
	if e := a.expect(EvtError); e.Error != "That user is no longer online." {
		t.Errorf("error = %q", e.Error)
	}
}

func TestPrivatePartner(t *testing.T) {
	for _, tc := range []struct {
		id, user, want string
		ok             bool
	}{
		{"dm:a:b", "a", "b", true},
		{"dm:a:b", "b", "a", true},
		{"dm:a:b", "c", "", false},
		{"dm:a:a", "a", "", false},
		{"dm:a", "a", "", false},
		{"room:a:b", "a", "", false},
	} {
		got, ok := privatePartner(tc.id, tc.user)
		if got != tc.want || ok != tc.ok {
			t.Errorf("privatePartner(%q, %q) = %q, %v", tc.id, tc.user, got, ok)
		}
	}
}

// Two instances share a bus and presence, like two servers on one Redis.
func TestAcrossInstances(t *testing.T) {
	b := bus.NewMemoryBus()
	p := bus.NewMemoryPresence()
	one := newInstance(t, b, p)
	two := newInstance(t, b, p)

	a := one.connect(t, ada)
	g := two.connect(t, grace)
	a.expectPresence(EvtUserJoined, grace)

	room := a.joinRoom("general")
	g.send(Command{Type: CmdJoinRoom, Room: "general"})
	g.expect(EvtRoomJoined)
	g.expect(EvtMessage)
	a.expect(EvtMessage)

	a.send(Command{Type: CmdSendMessage, RoomID: room.ID, Text: "from one"})
	if e := g.expect(EvtMessage); e.Text != "from one" {
		t.Errorf("Grace got %+v", e)
	}
	a.expect(EvtMessage)

	g.send(Command{Type: CmdStartPrivate, UserID: ada.ID})
	if e := a.expect(EvtRoomJoined); !e.Room.Private || e.Room.Name != "Grace" {
		t.Errorf("Ada got %+v", e)
	}
}

func TestShutdownClosesConnections(t *testing.T) {
	in := newSingleInstance(t)
	a := in.connect(t, ada)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := in.hub.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	var err error
	select {
	case err = <-a.ended:
	case <-time.After(2 * time.Second):
		t.Fatal("connection still open after shutdown")
	}
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Errorf("read after shutdown: %v, want close status going away", err)
	}
}

func TestRoomNames(t *testing.T) {
	for in, want := range map[string]string{
		"general":        "general",
		"  Go   Gophers": "Go Gophers",
		"café-2_b":       "café-2_b",
	} {
		if got, ok := cleanRoomName(in); !ok || got != want {
			t.Errorf("cleanRoomName(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "a:b", "a/b", "<b>", strings.Repeat("é", 33)} {
		if _, ok := cleanRoomName(in); ok {
			t.Errorf("cleanRoomName(%q) accepted", in)
		}
	}
	if privateRoomID("b", "a") != privateRoomID("a", "b") {
		t.Error("private room ID depends on who starts the chat")
	}
}
