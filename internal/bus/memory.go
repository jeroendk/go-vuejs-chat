package bus

import (
	"context"
	"slices"
	"sync"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
)

// subscriberBuffer is how many messages a subscriber may lag behind before
// Publish waits for it.
const subscriberBuffer = 256

// MemoryBus is a Bus within one process.
type MemoryBus struct {
	mu   sync.Mutex
	subs []*memorySub
}

type memorySub struct {
	ch   chan []byte
	done <-chan struct{}
}

// NewMemoryBus returns an empty MemoryBus.
func NewMemoryBus() *MemoryBus { return &MemoryBus{} }

// Publish implements Bus.
func (b *MemoryBus) Publish(ctx context.Context, msg []byte) error {
	b.mu.Lock()
	subs := slices.Clone(b.subs)
	b.mu.Unlock()

	for _, s := range subs {
		select {
		case s.ch <- msg:
		case <-s.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Subscribe implements Bus.
func (b *MemoryBus) Subscribe(ctx context.Context) (<-chan []byte, error) {
	s := &memorySub{ch: make(chan []byte, subscriberBuffer), done: ctx.Done()}

	b.mu.Lock()
	b.subs = append(b.subs, s)
	b.mu.Unlock()

	context.AfterFunc(ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.subs = slices.DeleteFunc(b.subs, func(x *memorySub) bool { return x == s })
	})
	return s.ch, nil
}

// MemoryPresence is a Presence within one process.
type MemoryPresence struct {
	mu    sync.Mutex
	users map[string]auth.User
}

// NewMemoryPresence returns an empty MemoryPresence.
func NewMemoryPresence() *MemoryPresence {
	return &MemoryPresence{users: make(map[string]auth.User)}
}

// Add implements Presence.
func (p *MemoryPresence) Add(_ context.Context, user auth.User) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.users[user.ID] = user
	return nil
}

// Remove implements Presence.
func (p *MemoryPresence) Remove(_ context.Context, userID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.users, userID)
	return nil
}

// Lookup implements Presence.
func (p *MemoryPresence) Lookup(_ context.Context, userID string) (auth.User, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	u, ok := p.users[userID]
	return u, ok, nil
}

// Online implements Presence.
func (p *MemoryPresence) Online(_ context.Context) ([]auth.User, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	users := make([]auth.User, 0, len(p.users))
	for _, u := range p.users {
		users = append(users, u)
	}
	return users, nil
}
