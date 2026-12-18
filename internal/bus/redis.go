package bus

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
)

// RedisBus is a Bus on a Redis pub/sub channel.
type RedisBus struct {
	rdb     *redis.Client
	channel string
}

// NewRedisBus returns a Bus that publishes on the given Redis channel.
func NewRedisBus(rdb *redis.Client, channel string) *RedisBus {
	return &RedisBus{rdb: rdb, channel: channel}
}

// Publish implements Bus.
func (b *RedisBus) Publish(ctx context.Context, msg []byte) error {
	return b.rdb.Publish(ctx, b.channel, msg).Err()
}

// Subscribe implements Bus. If the connection to Redis drops, go-redis
// reconnects and subscribes again; messages published in between are lost.
func (b *RedisBus) Subscribe(ctx context.Context) (<-chan []byte, error) {
	ps := b.rdb.Subscribe(ctx, b.channel)
	// Wait for Redis to confirm, so nothing published after this returns is
	// missed.
	if _, err := ps.Receive(ctx); err != nil {
		ps.Close()
		return nil, err
	}

	in := ps.Channel()
	out := make(chan []byte, subscriberBuffer)
	go func() {
		defer ps.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case m, ok := <-in:
				if !ok {
					return
				}
				select {
				case out <- []byte(m.Payload):
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// presencePrefix starts the key of every instance's presence hash.
const presencePrefix = "chat:presence:"

// RedisPresence is a Presence in Redis. Each instance keeps its own hash of
// online users (user ID → user JSON) that expires unless Run keeps refreshing
// it, so the users of an instance that crashes go offline after the TTL.
type RedisPresence struct {
	rdb *redis.Client
	key string
	ttl time.Duration

	mu    sync.Mutex // guards local and orders writes to Redis
	local map[string]auth.User
}

// NewRedisPresence returns a Presence for the instance with the given ID.
// Call Run to keep its entries alive.
func NewRedisPresence(rdb *redis.Client, instanceID string, ttl time.Duration) *RedisPresence {
	return &RedisPresence{
		rdb:   rdb,
		key:   presencePrefix + instanceID,
		ttl:   ttl,
		local: make(map[string]auth.User),
	}
}

// Run refreshes this instance's entries until ctx is done, then deletes them.
func (p *RedisPresence) Run(ctx context.Context) {
	ticker := time.NewTicker(p.ttl / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			p.rdb.Del(cleanup, p.key)
			cancel()
			return
		case <-ticker.C:
			// Write every entry again, not only the TTL: Redis may have
			// restarted and lost them.
			_ = p.write(ctx)
		}
	}
}

// writeLocked replaces this instance's hash with the local users, in one
// transaction, so entries removed meanwhile cannot come back. Call it with
// p.mu held: holding it across the round trip keeps writes in order.
func (p *RedisPresence) writeLocked(ctx context.Context) error {
	values := make([]any, 0, 2*len(p.local))
	for id, u := range p.local {
		data, err := json.Marshal(u)
		if err != nil {
			return err
		}
		values = append(values, id, data)
	}

	_, err := p.rdb.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Del(ctx, p.key)
		if len(values) > 0 {
			pipe.HSet(ctx, p.key, values...)
			pipe.Expire(ctx, p.key, p.ttl)
		}
		return nil
	})
	return err
}

func (p *RedisPresence) write(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writeLocked(ctx)
}

// Add implements Presence.
func (p *RedisPresence) Add(ctx context.Context, user auth.User) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.local[user.ID] = user
	return p.writeLocked(ctx)
}

// Remove implements Presence.
func (p *RedisPresence) Remove(ctx context.Context, userID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.local, userID)
	return p.writeLocked(ctx)
}

// Lookup implements Presence.
func (p *RedisPresence) Lookup(ctx context.Context, userID string) (auth.User, bool, error) {
	keys, err := p.keys(ctx)
	if err != nil {
		return auth.User{}, false, err
	}
	for _, key := range keys {
		data, err := p.rdb.HGet(ctx, key, userID).Bytes()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return auth.User{}, false, err
		}
		var u auth.User
		if err := json.Unmarshal(data, &u); err != nil {
			return auth.User{}, false, err
		}
		return u, true, nil
	}
	return auth.User{}, false, nil
}

// Online implements Presence.
func (p *RedisPresence) Online(ctx context.Context) ([]auth.User, error) {
	keys, err := p.keys(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	users := []auth.User{}
	for _, key := range keys {
		values, err := p.rdb.HVals(ctx, key).Result()
		if err != nil {
			return nil, err
		}
		for _, v := range values {
			var u auth.User
			if err := json.Unmarshal([]byte(v), &u); err != nil {
				return nil, err
			}
			if !seen[u.ID] {
				seen[u.ID] = true
				users = append(users, u)
			}
		}
	}
	return users, nil
}

// keys returns the presence hash of every instance.
func (p *RedisPresence) keys(ctx context.Context) ([]string, error) {
	iter := p.rdb.Scan(ctx, 0, presencePrefix+"*", 100).Iterator()
	keys := slices.Collect(iter.Vals(ctx))
	return keys, iter.Err()
}
