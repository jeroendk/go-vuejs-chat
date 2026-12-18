package chat

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
)

const (
	// maxMessageSize is the largest message a browser may send, in bytes.
	maxMessageSize = 16 << 10
	// sendBuffer is how many events may wait for a slow connection before
	// it is dropped.
	sendBuffer = 256
	// writeTimeout bounds a single write to the browser.
	writeTimeout = 10 * time.Second
	// pingInterval is how often the server checks that the browser is
	// still there; pongTimeout is how long it waits for the answer.
	pingInterval = 30 * time.Second
	pongTimeout  = 10 * time.Second
)

// Client is one WebSocket connection. A user with two browser tabs has two.
type Client struct {
	hub     *Hub
	conn    *websocket.Conn
	user    auth.User
	send    chan []byte
	limiter *rate.Limiter

	// rooms holds the IDs of the rooms this connection is in. Guarded by
	// hub.mu.
	rooms map[string]struct{}

	closeOnce   sync.Once
	closed      chan struct{}
	closeCode   websocket.StatusCode
	closeReason string
}

func newClient(hub *Hub, conn *websocket.Conn, user auth.User) *Client {
	return &Client{
		hub:     hub,
		conn:    conn,
		user:    user,
		send:    make(chan []byte, sendBuffer),
		limiter: rate.NewLimiter(5, 10), // 5 commands a second, bursts of 10
		rooms:   make(map[string]struct{}),
		closed:  make(chan struct{}),
	}
}

// enqueue queues msg for the browser without blocking. A connection that
// cannot keep up is closed, so it never holds up a room. The send channel is
// never closed, so enqueue is safe to call at any time.
func (c *Client) enqueue(msg []byte) {
	select {
	case <-c.closed:
		return
	default:
	}
	select {
	case c.send <- msg:
	default:
		c.close(websocket.StatusPolicyViolation, "connection too slow")
	}
}

func (c *Client) sendEvent(e Event) {
	data, err := json.Marshal(e)
	if err != nil {
		c.hub.log.Error("encode event", "err", err)
		return
	}
	c.enqueue(data)
}

func (c *Client) sendError(msg string) {
	c.sendEvent(Event{Type: EvtError, Error: msg})
}

// close asks the write loop to close the connection with code and reason.
func (c *Client) close(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		c.closeCode = code
		c.closeReason = reason
		close(c.closed)
	})
}

// readLoop handles commands from the browser until the connection ends.
func (c *Client) readLoop(ctx context.Context) {
	for {
		typ, data, err := c.conn.Read(ctx)
		if err != nil {
			c.hub.log.Debug("websocket read ended", "user", c.user.ID, "err", err)
			return
		}
		if typ != websocket.MessageText {
			c.sendError("Send JSON text messages.")
			continue
		}
		if !c.limiter.Allow() {
			c.sendError("Slow down: you are sending too many messages.")
			continue
		}
		var cmd Command
		if err := json.Unmarshal(data, &cmd); err != nil {
			c.sendError("Invalid message.")
			continue
		}
		c.hub.handleCommand(ctx, c, cmd)
	}
}

// writeLoop sends queued events and pings until ctx is done or the
// connection is closed.
func (c *Client) writeLoop(ctx context.Context) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-c.closed:
			c.conn.Close(c.closeCode, c.closeReason)
			return

		case msg := <-c.send:
			wctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				c.conn.CloseNow()
				return
			}

		case <-ticker.C:
			pctx, cancel := context.WithTimeout(ctx, pongTimeout)
			err := c.conn.Ping(pctx)
			cancel()
			if err != nil {
				c.conn.CloseNow()
				return
			}
		}
	}
}
