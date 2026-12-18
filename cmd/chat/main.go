// Command chat runs the chat server.
//
// Configure it with environment variables; see README.md.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
	"github.com/jeroendk/go-vuejs-chat/internal/bus"
	"github.com/jeroendk/go-vuejs-chat/internal/chat"
	"github.com/jeroendk/go-vuejs-chat/internal/config"
	"github.com/jeroendk/go-vuejs-chat/internal/server"
	"github.com/jeroendk/go-vuejs-chat/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("chat server stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	users, err := store.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer users.Close()

	secret := []byte(cfg.JWTSecret)
	if len(secret) == 0 {
		secret = []byte(rand.Text() + rand.Text())
		log.Warn("JWT_SECRET is not set: using a random secret, so sessions end when the server restarts " +
			"and do not work across instances")
	}
	tokens, err := auth.NewTokens(secret, cfg.SessionTTL)
	if err != nil {
		return fmt.Errorf("JWT_SECRET: %w", err)
	}

	// The hub runs until the very end, after the HTTP server has stopped.
	hubCtx, stopHub := context.WithCancel(context.WithoutCancel(ctx))
	defer stopHub()

	var b bus.Bus
	var presence bus.Presence
	var presenceDone chan struct{}
	if cfg.RedisURL == "" {
		log.Info("REDIS_URL is not set: running as a single instance without Redis")
		b = bus.NewMemoryBus()
		presence = bus.NewMemoryPresence()
	} else {
		opt, err := redis.ParseURL(cfg.RedisURL)
		if err != nil {
			return fmt.Errorf("REDIS_URL: %w", err)
		}
		rdb := redis.NewClient(opt)
		defer rdb.Close()

		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = rdb.Ping(pingCtx).Err()
		cancel()
		if err != nil {
			return fmt.Errorf("connect to Redis: %w", err)
		}

		b = bus.NewRedisBus(rdb, "chat:events")
		p := bus.NewRedisPresence(rdb, uuid.NewString(), 30*time.Second)
		presenceDone = make(chan struct{})
		go func() {
			defer close(presenceDone)
			p.Run(hubCtx)
		}()
		presence = p
		log.Info("connected to Redis", "addr", opt.Addr)
	}

	hub := chat.NewHub(b, presence, log)
	if err := hub.Start(hubCtx); err != nil {
		return err
	}

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: server.New(server.Config{
			Users:          users,
			Tokens:         tokens,
			Hub:            hub,
			Log:            log,
			StaticDir:      cfg.StaticDir,
			SecureCookies:  cfg.SecureCookies,
			AllowedOrigins: cfg.AllowedOrigins,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return hubCtx },
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	log.Info("chat server listening", "addr", cfg.Addr)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("stop HTTP server", "err", err)
	}
	if err := hub.Shutdown(shutdownCtx); err != nil {
		log.Error("close chat connections", "err", err)
	}
	stopHub()
	if presenceDone != nil {
		<-presenceDone // removes this instance's users from Redis
	}
	return nil
}
