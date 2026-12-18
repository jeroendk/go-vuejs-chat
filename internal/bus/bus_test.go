package bus

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
)

func newRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })
	return mr, rdb
}

func receive(t *testing.T, ch <-chan []byte) string {
	t.Helper()
	select {
	case msg := <-ch:
		return string(msg)
	case <-time.After(2 * time.Second):
		t.Fatal("no message received")
		return ""
	}
}

// testBus checks that every subscriber gets every message, and that a
// cancelled subscription does not block publishers.
func testBus(t *testing.T, b Bus) {
	ctx := t.Context()

	sub1, err := b.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(ctx)
	sub2, err := b.Subscribe(ctx2)
	if err != nil {
		t.Fatal(err)
	}

	if err := b.Publish(ctx, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, sub1); got != "one" {
		t.Errorf("subscriber 1 got %q", got)
	}
	if got := receive(t, sub2); got != "one" {
		t.Errorf("subscriber 2 got %q", got)
	}

	cancel2()
	for i := range subscriberBuffer + 10 {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := b.Publish(pctx, []byte("more"))
		cancel()
		if err != nil {
			t.Fatalf("publish %d after a subscriber left: %v", i, err)
		}
		receive(t, sub1)
	}
}

func TestMemoryBus(t *testing.T) { testBus(t, NewMemoryBus()) }

func TestRedisBus(t *testing.T) {
	_, rdb := newRedis(t)
	testBus(t, NewRedisBus(rdb, "test"))
}

var (
	ada   = auth.User{ID: "1", Name: "Ada"}
	grace = auth.User{ID: "2", Name: "Grace", Guest: true}
)

func ids(users []auth.User) []string {
	var out []string
	for _, u := range users {
		out = append(out, u.ID)
	}
	slices.Sort(out)
	return out
}

func TestMemoryPresence(t *testing.T) {
	ctx := t.Context()
	p := NewMemoryPresence()
	p.Add(ctx, ada)
	p.Add(ctx, grace)

	if got, ok, _ := p.Lookup(ctx, "2"); !ok || got != grace {
		t.Errorf("Lookup(2) = %v, %v", got, ok)
	}
	p.Remove(ctx, "2")
	if _, ok, _ := p.Lookup(ctx, "2"); ok {
		t.Error("removed user still online")
	}
	online, _ := p.Online(ctx)
	if !slices.Equal(ids(online), []string{"1"}) {
		t.Errorf("Online = %v", online)
	}
}

func TestRedisPresenceAcrossInstances(t *testing.T) {
	ctx := t.Context()
	mr, rdb := newRedis(t)
	a := NewRedisPresence(rdb, "a", 30*time.Second)
	b := NewRedisPresence(rdb, "b", 30*time.Second)

	a.Add(ctx, ada)
	b.Add(ctx, ada) // a second tab, on another instance
	b.Add(ctx, grace)

	online, err := a.Online(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids(online), []string{"1", "2"}) {
		t.Errorf("Online = %v, want each user once", online)
	}
	if got, ok, err := a.Lookup(ctx, "2"); err != nil || !ok || got != grace {
		t.Errorf("Lookup(2) on the other instance = %v, %v, %v", got, ok, err)
	}

	b.Remove(ctx, "1")
	if _, ok, _ := b.Lookup(ctx, "1"); !ok {
		t.Error("user offline while still on instance a")
	}

	// Instance b stops refreshing (it crashed): its users go offline.
	mr.FastForward(31 * time.Second)
	if _, ok, _ := a.Lookup(ctx, "2"); ok {
		t.Error("user of a crashed instance still online after the TTL")
	}
}

// A refresh replaces the hash, so a removed user cannot come back.
func TestRedisPresenceRefreshReplaces(t *testing.T) {
	ctx := t.Context()
	mr, rdb := newRedis(t)
	p := NewRedisPresence(rdb, "a", 30*time.Second)
	p.Add(ctx, ada)
	p.Add(ctx, grace)

	// A stale entry, as left by a failed HDEL or an older write.
	mr.HSet(presencePrefix+"a", "ghost", `{"id":"ghost","name":"Ghost"}`)
	p.Remove(ctx, "1")
	if err := p.write(ctx); err != nil {
		t.Fatal(err)
	}
	if fields, _ := mr.HKeys(presencePrefix + "a"); !slices.Equal(fields, []string{"2"}) {
		t.Errorf("fields after refresh = %v, want [2]", fields)
	}

	p.Remove(ctx, "2")
	if mr.Exists(presencePrefix + "a") {
		t.Error("hash left behind with no users")
	}
}

func TestRedisPresenceRunCleansUp(t *testing.T) {
	mr, rdb := newRedis(t)
	p := NewRedisPresence(rdb, "a", 30*time.Second)
	p.Add(t.Context(), ada)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()
	cancel()
	<-done

	if mr.Exists(presencePrefix + "a") {
		t.Error("presence key left behind after Run stopped")
	}
}
