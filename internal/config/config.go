// Package config reads the server's settings from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds the server's settings. See README.md for each variable.
type Config struct {
	Addr           string        // ADDR
	DatabasePath   string        // DATABASE_PATH
	RedisURL       string        // REDIS_URL; empty runs without Redis
	JWTSecret      string        // JWT_SECRET; empty uses a random secret
	SessionTTL     time.Duration // SESSION_TTL
	StaticDir      string        // STATIC_DIR
	SecureCookies  bool          // SECURE_COOKIES
	AllowedOrigins []string      // ALLOWED_ORIGINS, comma-separated
	LogLevel       slog.Level    // LOG_LEVEL
}

// Load reads the settings from the environment.
func Load() (Config, error) {
	cfg := Config{
		Addr:         env("ADDR", ":8080"),
		DatabasePath: env("DATABASE_PATH", "chat.db"),
		RedisURL:     os.Getenv("REDIS_URL"),
		JWTSecret:    os.Getenv("JWT_SECRET"),
		StaticDir:    env("STATIC_DIR", "web/dist"),
	}

	var err error
	if cfg.SessionTTL, err = time.ParseDuration(env("SESSION_TTL", "24h")); err != nil {
		return cfg, fmt.Errorf("SESSION_TTL: %w", err)
	}
	if cfg.SecureCookies, err = strconv.ParseBool(env("SECURE_COOKIES", "false")); err != nil {
		return cfg, fmt.Errorf("SECURE_COOKIES: %w", err)
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); err != nil {
		return cfg, fmt.Errorf("LOG_LEVEL: %w", err)
	}
	for o := range strings.SplitSeq(os.Getenv("ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			cfg.AllowedOrigins = append(cfg.AllowedOrigins, o)
		}
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
