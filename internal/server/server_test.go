package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
	"github.com/jeroendk/go-vuejs-chat/internal/bus"
	"github.com/jeroendk/go-vuejs-chat/internal/chat"
	"github.com/jeroendk/go-vuejs-chat/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	users, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { users.Close() })

	tokens, err := auth.NewTokens([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := chat.NewHub(bus.NewMemoryBus(), bus.NewMemoryPresence(), log)
	if err := hub.Start(ctx); err != nil {
		t.Fatal(err)
	}

	static := t.TempDir()
	os.WriteFile(filepath.Join(static, "index.html"), []byte("<h1>chat</h1>"), 0o644)

	srv := httptest.NewServer(New(Config{
		Users:     users,
		Tokens:    tokens,
		Hub:       hub,
		Log:       log,
		StaticDir: static,
	}))
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		hub.Shutdown(sctx)
		srv.Close()
	})
	return srv
}

// browser is an HTTP client with its own cookie jar.
type browser struct {
	t   *testing.T
	srv *httptest.Server
	c   *http.Client
}

func newBrowser(t *testing.T, srv *httptest.Server) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, srv: srv, c: &http.Client{Jar: jar}}
}

// post sends body as JSON and returns the status and decoded response.
func (b *browser) post(path, body string) (int, map[string]any) {
	b.t.Helper()
	resp, err := b.c.Post(b.srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	return decode(b.t, resp)
}

func (b *browser) get(path string) (int, map[string]any) {
	b.t.Helper()
	resp, err := b.c.Get(b.srv.URL + path)
	if err != nil {
		b.t.Fatal(err)
	}
	return decode(b.t, resp)
}

func decode(t *testing.T, resp *http.Response) (int, map[string]any) {
	t.Helper()
	defer resp.Body.Close()
	var body map[string]any
	if resp.Header.Get("Content-Type") == "application/json" {
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, body
}

func userName(body map[string]any) string {
	u, _ := body["user"].(map[string]any)
	name, _ := u["name"].(string)
	return name
}

func TestRegisterLoginLogout(t *testing.T) {
	srv := newTestServer(t)
	b := newBrowser(t, srv)

	if status, _ := b.get("/api/me"); status != http.StatusUnauthorized {
		t.Errorf("me before login: %d", status)
	}

	status, body := b.post("/api/register", `{"username":"ada","password":"analytical engine","name":"Ada Lovelace"}`)
	if status != http.StatusCreated || userName(body) != "Ada Lovelace" {
		t.Fatalf("register: %d %v", status, body)
	}
	if status, body := b.get("/api/me"); status != http.StatusOK || userName(body) != "Ada Lovelace" {
		t.Errorf("me after register: %d %v", status, body)
	}

	if status, _ := b.post("/api/logout", ``); status != http.StatusNoContent {
		t.Errorf("logout: %d", status)
	}
	if status, _ := b.get("/api/me"); status != http.StatusUnauthorized {
		t.Errorf("me after logout: %d", status)
	}

	status, body = b.post("/api/login", `{"username":"ADA","password":"analytical engine"}`)
	if status != http.StatusOK || userName(body) != "Ada Lovelace" {
		t.Errorf("login: %d %v", status, body)
	}
}

func TestRegisterValidation(t *testing.T) {
	srv := newTestServer(t)
	b := newBrowser(t, srv)
	b.post("/api/register", `{"username":"ada","password":"analytical engine"}`)

	for body, want := range map[string]int{
		`{"username":"Ada","password":"another password"}`:           http.StatusConflict,
		`{"username":"a","password":"long enough"}`:                  http.StatusBadRequest,
		`{"username":"has space","password":"long enough"}`:          http.StatusBadRequest,
		`{"username":"grace","password":"short"}`:                    http.StatusBadRequest,
		`{"username":"grace","password":"long enough","name":" "}`:   http.StatusBadRequest,
		`{"username":"grace","password":"long enough","admin":true}`: http.StatusBadRequest,
		`not json`: http.StatusBadRequest,
	} {
		if status, _ := b.post("/api/register", body); status != want {
			t.Errorf("register %s: %d, want %d", body, status, want)
		}
	}
}

func TestLoginFailures(t *testing.T) {
	srv := newTestServer(t)
	b := newBrowser(t, srv)
	b.post("/api/register", `{"username":"ada","password":"analytical engine"}`)
	b.post("/api/logout", ``)

	for _, body := range []string{
		`{"username":"ada","password":"wrong password"}`,
		`{"username":"nobody","password":"analytical engine"}`,
	} {
		status, resp := b.post("/api/login", body)
		if status != http.StatusUnauthorized || resp["error"] != "Wrong username or password." {
			t.Errorf("login %s: %d %v", body, status, resp)
		}
	}
	if status, _ := b.get("/api/me"); status != http.StatusUnauthorized {
		t.Errorf("logged in after failed logins: %d", status)
	}
}

func TestJSONContentTypeRequired(t *testing.T) {
	srv := newTestServer(t)
	resp, err := http.Post(srv.URL+"/api/guest", "application/x-www-form-urlencoded", strings.NewReader(`{"name":"Ada"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("form post: %d, want 400", resp.StatusCode)
	}
	if len(resp.Cookies()) != 0 {
		t.Error("form post started a session")
	}
}

func TestSessionCookie(t *testing.T) {
	srv := newTestServer(t)
	resp, err := http.Post(srv.URL+"/api/guest", "application/json", strings.NewReader(`{"name":"Ada"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies: %v", cookies)
	}
	c := cookies[0]
	if c.Name != sessionCookie || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 3600 {
		t.Errorf("cookie = %+v", c)
	}
}

func TestWebSocketNeedsSession(t *testing.T) {
	srv := newTestServer(t)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"

	_, resp, err := websocket.Dial(t.Context(), wsURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("dial without session: err %v, resp %v", err, resp)
	}

	b := newBrowser(t, srv)
	b.post("/api/guest", `{"name":"Ada"}`)

	// Another site cannot open a WebSocket with the user's cookie.
	_, resp, err = websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPClient: b.c,
		HTTPHeader: http.Header{"Origin": {"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("dial from another origin: err %v, resp %v", err, resp)
	}

	conn, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPClient: b.c,
		HTTPHeader: http.Header{"Origin": {srv.URL}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, data, err := conn.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var e chat.Event
	json.Unmarshal(data, &e)
	if e.Type != chat.EvtOnlineUsers || len(e.Users) != 1 || e.Users[0].Name != "Ada" || !e.Users[0].Guest {
		t.Errorf("first event = %s", data)
	}
}

func TestStaticFilesAndHeaders(t *testing.T) {
	srv := newTestServer(t)
	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "<h1>chat</h1>" {
		t.Errorf("GET /: %d %q", resp.StatusCode, body)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Error("no Content-Security-Policy header")
	}

	if status, body := newBrowser(t, srv).get("/api/nope"); status != http.StatusNotFound || body["error"] == nil {
		t.Errorf("unknown API path: %d %v", status, body)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{"  Ada   Lovelace ": "Ada Lovelace", "Zoë": "Zoë"} {
		if got, ok := cleanName(in); !ok || got != want {
			t.Errorf("cleanName(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "   ", "a\x00b", strings.Repeat("x", 33)} {
		if _, ok := cleanName(in); ok {
			t.Errorf("cleanName(%q) accepted", in)
		}
	}
}
