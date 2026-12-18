package chat

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
)

// Commands the browser sends over the WebSocket.
const (
	CmdJoinRoom     = "join-room"     // Room: name of a public room
	CmdLeaveRoom    = "leave-room"    // RoomID
	CmdStartPrivate = "start-private" // UserID: the user to chat with
	CmdSendMessage  = "send-message"  // RoomID, Text
)

// Command is a message from the browser.
type Command struct {
	Type   string `json:"type"`
	Room   string `json:"room,omitempty"`
	RoomID string `json:"roomId,omitempty"`
	UserID string `json:"userId,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Events the server sends over the WebSocket.
const (
	EvtOnlineUsers = "online-users" // Users: everyone online, sent on connect
	EvtUserJoined  = "user-joined"  // User
	EvtUserLeft    = "user-left"    // User
	EvtRoomJoined  = "room-joined"  // Room
	EvtMessage     = "message"      // ID, RoomID, Sender (none for notices), Text, SentAt
	EvtError       = "error"        // Error
)

// Event is a message to the browser.
type Event struct {
	Type   string      `json:"type"`
	ID     string      `json:"id,omitempty"`
	Users  []auth.User `json:"users,omitempty"`
	User   *auth.User  `json:"user,omitempty"`
	Room   *RoomInfo   `json:"room,omitempty"`
	RoomID string      `json:"roomId,omitempty"`
	Sender *auth.User  `json:"sender,omitempty"`
	Text   string      `json:"text,omitempty"`
	SentAt time.Time   `json:"sentAt,omitzero"`
	Error  string      `json:"error,omitempty"`
}

// RoomInfo describes a room to the browser. For a private room the name is
// the other user's name, so it differs per participant.
type RoomInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Private bool   `json:"private"`
}

// Kinds of busMessage.
const (
	busRoom      = "room"      // deliver Event to the members of RoomID
	busBroadcast = "broadcast" // deliver Event to every client
	busPrivate   = "private"   // add both Users to the private room RoomID
)

// busMessage travels between server instances over the bus.
type busMessage struct {
	Type   string      `json:"type"`
	RoomID string      `json:"roomId,omitempty"`
	Event  *Event      `json:"event,omitempty"`
	Users  []auth.User `json:"users,omitempty"`
}

const (
	maxRoomNameLen = 32
	maxTextLen     = 2000

	publicRoomPrefix  = "room:"
	privateRoomPrefix = "dm:"
)

// cleanRoomName trims a public room name and reports whether it is valid:
// 1 to 32 letters, digits, spaces, '-' or '_'.
func cleanRoomName(name string) (string, bool) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || utf8.RuneCountInString(name) > maxRoomNameLen {
		return "", false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' && r != '_' {
			return "", false
		}
	}
	return name, true
}

// publicRoomID is the ID of a public room. Names that differ only in case
// are the same room.
func publicRoomID(name string) string {
	return publicRoomPrefix + strings.ToLower(name)
}

// privateRoomID is the ID of the private room of two users. It is the same
// whichever of them starts the chat.
func privateRoomID(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return privateRoomPrefix + a + ":" + b
}

// privatePartner returns the other user of private room id, if userID is one
// of its two users.
func privatePartner(id, userID string) (string, bool) {
	rest, ok := strings.CutPrefix(id, privateRoomPrefix)
	if !ok {
		return "", false
	}
	a, b, ok := strings.Cut(rest, ":")
	switch {
	case !ok || a == b:
		return "", false
	case a == userID:
		return b, true
	case b == userID:
		return a, true
	}
	return "", false
}

func isPrivateRoom(id string) bool {
	return strings.HasPrefix(id, privateRoomPrefix)
}
