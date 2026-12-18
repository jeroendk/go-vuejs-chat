// Package server is the HTTP side of the chat: the JSON API for accounts and
// sessions, the WebSocket endpoint and the frontend's static files.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
	"github.com/jeroendk/go-vuejs-chat/internal/chat"
	"github.com/jeroendk/go-vuejs-chat/internal/store"
)

// sessionCookie holds the session token. It is HttpOnly, so scripts on the
// page cannot read it, and the browser sends it along with the WebSocket
// handshake, so the token never ends up in a URL.
const sessionCookie = "chat_session"

// maxBodySize limits JSON request bodies.
const maxBodySize = 4 << 10

// Users is the account storage the server needs.
type Users interface {
	CreateUser(ctx context.Context, u store.User) error
	UserByUsername(ctx context.Context, username string) (store.User, error)
}

// Config holds what the server needs to run.
type Config struct {
	Users  Users
	Tokens *auth.Tokens
	Hub    *chat.Hub
	Log    *slog.Logger

	// StaticDir holds the built frontend. Empty serves no frontend.
	StaticDir string
	// SecureCookies marks the session cookie Secure. Turn it on when the
	// site is served over HTTPS, also behind a proxy that ends TLS.
	SecureCookies bool
	// AllowedOrigins lists extra host patterns (path.Match syntax) that may
	// open a WebSocket, besides the server's own host.
	AllowedOrigins []string
}

type server struct {
	Config
}

// New returns the HTTP handler of the chat.
func New(cfg Config) http.Handler {
	s := &server{Config: cfg}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/register", s.handleRegister)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/guest", s.handleGuest)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "Not found.")
	})
	mux.HandleFunc("GET /ws", s.handleWebSocket)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if cfg.StaticDir != "" {
		files := http.FileServer(http.Dir(cfg.StaticDir))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			files.ServeHTTP(w, r)
		})
	}

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy",
			"default-src 'self'; connect-src 'self'; img-src 'self' data:; "+
				"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	user, ok := s.sessionUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "Log in first.")
		return
	}

	// Accept checks that the Origin header matches the host (or one of
	// AllowedOrigins). Since the browser sends the session cookie
	// automatically, that check is what stops other sites from opening a
	// WebSocket in the user's name.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: s.AllowedOrigins,
	})
	if err != nil {
		s.Log.Debug("websocket handshake failed", "err", err)
		return
	}
	s.Hub.Serve(r.Context(), conn, user)
}

// sessionUser returns the user of the request's session cookie.
func (s *server) sessionUser(r *http.Request) (auth.User, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return auth.User{}, false
	}
	user, err := s.Tokens.Parse(cookie.Value)
	if err != nil {
		return auth.User{}, false
	}
	return user, true
}

func (s *server) startSession(w http.ResponseWriter, user auth.User) error {
	token, err := s.Tokens.Issue(user)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(s.Tokens.TTL() / time.Second),
		HttpOnly: true,
		Secure:   s.SecureCookies,
		SameSite: http.SameSiteStrictMode,
	})
	return nil
}

func (s *server) endSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.SecureCookies,
		SameSite: http.SameSiteStrictMode,
	})
}

// errBadRequest carries a message for the client.
type errBadRequest struct{ msg string }

func (e errBadRequest) Error() string { return e.msg }

// decodeJSON reads a JSON request body into v. It insists on the JSON
// content type: a cross-site form cannot send that without a CORS preflight,
// which this server does not allow.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		return errBadRequest{"Send a JSON body (Content-Type: application/json)."}
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBadRequest{"The request body is not valid JSON for this endpoint."}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeRequestError answers a request that failed with err.
func (s *server) writeRequestError(w http.ResponseWriter, err error) {
	var bad errBadRequest
	if errors.As(err, &bad) {
		writeError(w, http.StatusBadRequest, bad.msg)
		return
	}
	s.Log.Error("request failed", "err", err)
	writeError(w, http.StatusInternalServerError, "Something went wrong.")
}
