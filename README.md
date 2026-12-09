# gateway

Extensible API gateway in Go. Reads backends and routes from YAML,
proxies requests via `httputil.ReverseProxy`, applies per-backend
timeouts and custom headers, and carries a complete auth system
(argon2id registration, JWT access tokens, Redis refresh rotation with
revocation). Sits in front of multiple backend services.

## Progress

### Done — Part 1 (Phases 0-12)

- [x] Phases 1-4 — skeleton server, YAML config + reverse proxy,
      per-backend service config (defaults merge, timeouts, headers),
      middleware stack + uniform error envelope
- [x] Phase 5 — graceful shutdown (`http.Server`, SIGINT/SIGTERM,
      shutdown deadline) + config restructure (`server:` block)
- [x] Phase 6 — dockerization (multi-stage Dockerfiles, compose with
      gateway + music + postgres + redis)
- [x] Phase 7 — Postgres pool (`pgx`) + migrations (`golang-migrate`)
- [x] Phase 7.5 — `/api` prefix on proxied routes, stripped before
      forwarding (`httputil.ProxyRequest` rewriting)
- [x] Phase 8 — user registration with argon2id (PHC format, unique
      email constraint → 409)
- [x] Phase 9 — login + JWT access tokens (HS256, sub/iat/exp/jti/iss)
- [x] Phase 10 — opaque refresh tokens in Redis with rotation on
      refresh
- [x] Phase 11 — auth middleware, per-route `public` flag
      (fail-closed default)
- [x] Phase 12 — logout + token revocation (jti blocklist, TTL =
      remaining access lifetime, idempotent)

### In progress — intermediate plans (12.x)

Written from a read-only security audit
(`gateway/.analysis/code/20261208-120138-security-review.md`) and a
testing detour:

- [x] 12.1 — main.go restructure: native handlers move into
      `internal/api` (handler struct + methods), config defect fixes
      (refresh TTL tag + default), honest health check
- [ ] 12.2 — unit testing: table-driven suites for every package,
      middleware and proxy tests via `httptest`, Redis store tests on
      an in-memory server, handler tests over interface seams
- [ ] 12.3 — input validation: password policy, email validation +
      normalization, login timing equalization
- [ ] 12.4 — auth hardening: rate limiting, JWT secret minimum
      length, atomic refresh consume, body size caps
- [ ] 12.5 — deployment hardening: loopback-only ports, non-root
      pinned containers, security headers, honest health check

### Planned

- [ ] Part 2 (Phases 13-16) — Vuetify management UI for the gateway
      (login, session lifecycle, logs, runtime-mutable settings),
      plus the admin endpoints it consumes (CORS allowlist, admin
      role, Postgres logs, settings override table)
- [ ] Part 3 (Phases 17-20) — OpenAPI route discovery: backends
      publish a spec, gateway syncs routes into Postgres, routing
      becomes database-driven, admin sync endpoints with atomic
      engine swap
- [ ] Backend health checking (`health_path` stored, not wired)
- [ ] Retry logic (`retries` stored, not wired)

Phase-by-phase build plans live in `../plans/`; the root README holds
the full index.

## AI disclosure

This project is built under a guided-learning workflow named "go-tutor":

- The plan documents in `../plans/`, this README, and `AGENTS.md` are
  AI-authored — prose only, no code. The plans deliberately describe
  what to write in conceptual terms so the human learner designs and
  types every line of source code themselves.
- The gateway and music source code is written entirely by the
  learner. The AI never creates, edits, or generates source files,
  never runs `go get`/`go mod tidy`, and never commits.
- The AI's role during implementation: reading code, reviewing
  learner-written changes in prose (naming what is wrong and why),
  explaining Go concepts on request, and running read-only
  verification commands (`go build`, `go vet`, greps).
- The security review referenced above was produced by an automated,
  read-only audit (the `security-review` skill): it maps the attack
  surface, cites findings with file/line evidence, and writes a
  report touching any code. The intermediate 12.x plans translate its 
  findings into the same learner-implements format.

## Configuration

### Environment variables

Env holds the bootstrap path and secrets only; everything else lives
in `config.yaml`.

| Variable | Description | Default |
|----------|-------------|---------|
| `CONFIG_FILE` | Path to YAML config | `config.yaml` |
| `POSTGRES_USER` | Postgres user (compose + gateway) | `gateway` |
| `POSTGRES_PASSWORD` | Postgres password (compose + gateway) | — |
| `POSTGRES_DB` | Postgres database name (compose + gateway) | `gateway` |
| `REDIS_PASSWORD` | Redis password (compose + gateway) | — |
| `DATABASE_URL` | Postgres connection string (built from `POSTGRES_*` in compose) | required |
| `JWT_SECRET` | JWT signing secret (env-only, required) | required |
| `REDIS_URL` | Redis connection string (built from `REDIS_PASSWORD` in compose) | required |

Copy `.env.example` to `.env`. The `.env` file is gitignored. Compose
reads it automatically for `${VAR}` interpolation.

### YAML config (`config.yaml`)

```yaml
defaults:
  timeout: 10s
  health_path: /healthz
  retries: 0
  headers:
    X-Forwarded-By: sim-gateway

backends:
  - name: music
    url: http://music:8080
    timeout: 5s
    headers:
      X-Forwarded-Service: music

routes:
  - method: GET
    path: /albums
    backend: music
    public: false
  - method: GET
    path: /album/:id
    backend: music
    public: true
  - method: POST
    path: /album
    backend: music

server:
  addr: ":9000"
  log_level: "info"
  read_timeout: "10s"
  write_timeout: "10s"
  shutdown_timeout: "15s"
  request_timeout: "10s"

jwt:
  access_ttl: 15m
  refresh_ttl: 24h
```

- **Defaults merge:** backends inherit from `defaults` when a field is
  omitted. Headers extend defaults, do not replace them.
- **Timeout fallback:** empty timeout falls back to hardcoded `30s`.
  Invalid timeout string is a startup error.
- **Validation:** backend `name` and `url` required. Missing either is
  a startup error.
- **`public` flag:** absent means protected (fail-closed) — the route
  requires a Bearer token and passes the auth middleware's blocklist
  check.
- **Proxied paths carry the `/api` prefix** at the gateway; it is
  stripped before forwarding, so backends see their own paths.

## Architecture

```
gateway/
├── cmd/gateway/main.go              # entry point: wiring + server lifecycle
├── internal/
│   ├── api/handlers.go              # native endpoint handlers (Phase 12.1)
│   ├── config/config.go             # env loading + YAML server/jwt blocks
│   ├── logger/logger.go             # slog setup
│   ├── routing/config.go            # YAML structs + loader + defaults merge
│   ├── routing/proxy.go             # proxy table (name -> proxy + timeout + headers)
│   ├── middleware/logging.go       # per-request log line
│   ├── middleware/recovery.go       # panic recovery -> 500
│   ├── middleware/timeout.go        # global per-request deadline
│   ├── middleware/auth.go           # JWT verification + blocklist check
│   ├── auth/password.go             # argon2id hash + verify (PHC format)
│   ├── auth/jwt.go                  # access token issuance
│   ├── auth/verify.go               # token parse + verify
│   ├── store/db.go                  # pgxpool + golang-migrate runner
│   ├── store/users.go               # UserStore
│   ├── store/tokens.go              # TokenStore (refresh + blocklist)
│   └── httperr/respond.go           # uniform error envelope
├── migrations/                      # 000001 users (000002-000004: Part 2)
├── config.yaml                      # server + backends + routes + defaults + jwt
├── docker-compose.yaml              # gateway + music + postgres + redis
├── Dockerfile                       # multi-stage dev/prod
├── .env.example
├── go.mod
└── go.sum
```

## Running

### Docker Compose

```bash
docker compose up -d --build
curl -i localhost:9000/healthz          # 200 health check
curl -i localhost:9000/api/albums       # 401 without token (protected)
curl -i localhost:9000/api/album/1      # 200 (public route)
curl -i localhost:9000/api/nonexistent  # 404 unmatched route
docker compose stop music
curl -i localhost:9000/api/albums       # 502 uniform error envelope
```

Auth flow: `POST /register`, `POST /login` (returns access +
refresh pair), `Authorization: Bearer <access>` on protected routes,
`POST /refresh` rotates the pair, `POST /logout` revokes both.

### Bare metal

Start the backing services yourself (Postgres, Redis, a music
instance), then:

```bash
go run ./cmd/gateway
```
