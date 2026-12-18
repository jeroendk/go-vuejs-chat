# go-vuejs-chat

A chat application with a Go backend and a Vue 3 frontend, talking over
WebSockets. Users join public rooms or chat one-on-one, as a guest or with an
account. Several server instances can run side by side: Redis pub/sub carries
the messages between them.

> **Following the tutorial on [whichdev.com](https://www.whichdev.com/go-vuejs-chat/)?**
> The blog posts show the original code from 2020. Each part has a tag:
>
> | Part | Tag |
> | --- | --- |
> | 1. Basic chat with rooms | [`v1.0`](https://github.com/jeroendk/go-vuejs-chat/tree/v1.0) |
> | 2. Private chats | [`v2.0`](https://github.com/jeroendk/go-vuejs-chat/tree/v2.0) |
> | 3. Scaling with Redis pub/sub | [`v3.0`](https://github.com/jeroendk/go-vuejs-chat/tree/v3.0) |
> | 4. Authentication | [`v4.0`](https://github.com/jeroendk/go-vuejs-chat/tree/v4.0) |
>
> The `master` branch is a 2026 rewrite that builds on the same ideas with
> current libraries, fixes the bugs of the original and follows today's best
> practices. See [What changed since the tutorial](#what-changed-since-the-tutorial).

## Quick start

### With Docker

```bash
docker compose up --build
```

This starts Redis and **two** chat servers: <http://localhost:8080> and
<http://localhost:8081>. Open one of them in a private window, join the same
room on both, and see the messages cross between the servers.

### Without Docker

You need [Go](https://go.dev/dl/) 1.26 or later and [Node.js](https://nodejs.org/) 24 or later.

```bash
cd web && npm ci && npm run build && cd ..
go run ./cmd/chat
```

Open <http://localhost:8080>. Without `REDIS_URL` the server runs as a single
instance and needs no Redis.

### Developing

Run the Go server and the Vite dev server side by side:

```bash
go run ./cmd/chat
```

```bash
cd web && npm run dev
```

Open <http://localhost:5173>. Vite reloads the frontend as you edit it and
passes `/api` and `/ws` on to the Go server (set `BACKEND_URL` if that does
not run on `localhost:8080`).

Run the tests:

```bash
go test -race ./...
```

```bash
cd web && npm test
```

## Configuration

The server reads environment variables:

| Variable | Default | Meaning |
| --- | --- | --- |
| `ADDR` | `:8080` | Address to listen on. |
| `REDIS_URL` | _(empty)_ | Redis to connect instances, e.g. `redis://localhost:6379/0`. Empty runs a single instance without Redis. |
| `JWT_SECRET` | _(random)_ | Secret to sign session tokens, at least 32 bytes. Without it, sessions end when the server restarts. Instances that share a Redis need the same secret. |
| `SESSION_TTL` | `24h` | How long a login lasts. |
| `DATABASE_PATH` | `chat.db` | SQLite file with the user accounts. |
| `STATIC_DIR` | `web/dist` | The built frontend. |
| `SECURE_COOKIES` | `false` | Set to `true` when the site is served over HTTPS (also behind a proxy that ends TLS). |
| `ALLOWED_ORIGINS` | _(empty)_ | Extra hosts that may open a WebSocket, comma-separated, e.g. `chat.example.com`. The server's own host is always allowed. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |

Behind a reverse proxy such as nginx, pass the WebSocket upgrade on for `/ws`
(`proxy_http_version 1.1`, and the `Upgrade` and `Connection` headers) and
keep the `Host` header, so the origin check matches.

## How it works

```
browser ──HTTP──▶ /api/*   accounts and sessions (session cookie)
        ──WS────▶ /ws      chat ─┐
                                 │ publish        ┌─────────────┐
                    chat server ─┼───────────────▶│ Redis       │
                                 │◀───────────────│ pub/sub +   │
                                 │ every event    │ presence    │
                    chat server ─┘                └─────────────┘
```

* **Every chat event goes over the bus**, also on a single instance: a server
  publishes it, and every server (its own included) delivers it to the
  connections it holds. Without Redis the bus is in memory.
* **Presence**: each instance keeps the users it serves in a Redis hash that
  expires unless the instance keeps refreshing it, so the users of a crashed
  instance go offline by themselves.
* **Rooms** live only as long as someone is in them. A public room's ID comes
  from its name, a private room's from the two user IDs, so every instance
  agrees on them without a database.
* **Sessions** are signed JWTs in an `HttpOnly`, `SameSite=Strict` cookie. The
  browser sends the cookie along with the WebSocket handshake, so the token
  never appears in a URL, and the server checks the `Origin` header so other
  sites cannot open a WebSocket in a user's name.

| Path | Contents |
| --- | --- |
| [`cmd/chat`](cmd/chat) | The server's `main`: configuration, startup and graceful shutdown. |
| [`internal/chat`](internal/chat) | WebSocket connections, rooms and the message protocol. |
| [`internal/bus`](internal/bus) | Bus and presence, in memory and in Redis. |
| [`internal/server`](internal/server) | HTTP routes: accounts, sessions, WebSocket, static files. |
| [`internal/auth`](internal/auth) | Password hashing (Argon2id) and session tokens. |
| [`internal/store`](internal/store) | User accounts in SQLite. |
| [`web`](web) | The Vue 3 + TypeScript frontend, built with Vite. |

### The WebSocket protocol

Every message is one JSON object with a `type`.

| Browser → server | Fields |
| --- | --- |
| `join-room` | `room`: name of a public room |
| `leave-room` | `roomId` |
| `start-private` | `userId`: the user to chat with |
| `send-message` | `roomId`, `text` |

| Server → browser | Fields |
| --- | --- |
| `online-users` | `users`: everyone online; the first event after connecting |
| `user-joined`, `user-left` | `user` |
| `room-joined` | `room`: `id`, `name`, `private` |
| `message` | `id`, `roomId`, `sender` (missing for notices), `text`, `sentAt` |
| `error` | `error` |

### Known limitations

This is a teaching project, kept small on purpose:

* There is no message history: you see what is sent while you are connected.
* A session token is checked when the WebSocket opens. An open connection
  stays open after the token expires (logging out in the app does close it).
* Logins are not rate limited per IP; put a proxy with rate limiting in front
  of a public deployment. Password hashing is capped at a few at a time, so a
  burst of logins cannot exhaust memory.
* Every instance receives every event. That is simple and fine for many
  instances, but not for very large deployments.
* Presence across instances is eventually consistent: in rare timing cases a
  user who moves between instances can briefly show as offline.

## What changed since the tutorial

**It runs again.** The frontend loaded "the latest Vue" from a CDN, which
became Vue 3 and broke the Vue 2 code (issue #5); `go.sum` was incomplete; and
logging in needed a user you had to insert by hand. The frontend is now a Vue
3 + TypeScript app built with Vite, and anyone can register.

**Security**

* Dropped `polyfill.io`: the domain was taken over in 2024 and served malware.
* Session tokens now expire (the expiry claim was misnamed, so they never did),
  the signing secret is no longer in the source, and `dgrijalva/jwt-go`
  (unmaintained, CVE-2020-26160) is replaced by `golang-jwt/jwt/v5`.
* The token moved from the WebSocket URL to an `HttpOnly` cookie, with an
  origin check on the WebSocket.
* You could post to any room, private ones included, by sending its ID. Now
  you must be in the room.
* Logins take as long for unknown usernames as for wrong passwords, input is
  validated and limited, and each connection is rate limited.

**Bugs**

* Fixed data races on the server's maps (several goroutines read and wrote
  them without a lock), which could crash the server with
  `concurrent map read and map write`.
* Fixed a panic when a message was sent to a client that had just
  disconnected, and one slow client could no longer block a whole room.
* A private chat between A and B was a different room depending on who
  started it.
* The welcome message could get lost because the Redis subscription was not
  ready yet, and one invalid message stopped the pub/sub listener for good.
* Guests were stored in the database forever and listed as online after a
  restart. Guests now have a session of their own, so they keep their identity
  when the connection drops.
* The frontend reconnects with backoff, joins its rooms again, works over
  HTTPS (`wss://`), and handles names with special characters.

**Upkeep**

* Go 1.26, `redis/go-redis/v9`, `coder/websocket`, and the pure-Go
  `modernc.org/sqlite` (no C compiler needed). Unused dependencies are gone.
* Standard Go layout (`cmd/`, `internal/`), configuration from the environment,
  structured logging with `log/slog`, and graceful shutdown.
* Tests for the Go packages (run with the race detector) and the frontend
  state, a Dockerfile, CI on GitHub Actions and Dependabot.
