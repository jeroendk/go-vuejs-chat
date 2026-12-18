// Package bus connects chat server instances.
//
// Every instance publishes chat events on the Bus and receives all events,
// its own included. That is what lets you run several instances behind a load
// balancer: users on different instances still see each other's messages.
// Presence tracks which users are online on any instance.
//
// The in-memory implementations are for a single instance (and for tests);
// the Redis implementations are for one or more.
package bus

import (
	"context"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
)

// Bus delivers each published message to every subscriber.
type Bus interface {
	Publish(ctx context.Context, msg []byte) error

	// Subscribe returns a channel that receives every message published from
	// now on. The subscription is active when Subscribe returns and ends when
	// ctx is done. The channel is not closed: stop reading when ctx is done.
	Subscribe(ctx context.Context) (<-chan []byte, error)
}

// Presence tracks which users are online.
type Presence interface {
	// Add marks user online on this instance.
	Add(ctx context.Context, user auth.User) error
	// Remove marks the user offline on this instance.
	Remove(ctx context.Context, userID string) error
	// Lookup returns the user if they are online on any instance.
	Lookup(ctx context.Context, userID string) (auth.User, bool, error)
	// Online returns every user that is online on any instance.
	Online(ctx context.Context) ([]auth.User, error)
}
