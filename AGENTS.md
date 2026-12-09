# AGENTS.md

Invoke the `go-tutor` skill for this project.

## What go-tutor does

Guides Go learning through phased plans in `../plans/`. The agent
describes what to write in prose — no code blocks. You write all code.
The agent reviews, explains concepts, and adjusts plans on request. It
does not edit source files, run `go get`, or touch `go.mod`/`go.sum`.

## Plan structure

Part 1 (Phases 0-12) is written and implemented: skeleton, proxy,
middleware, graceful shutdown, Dockerization, Postgres, registration,
login with JWT access tokens, Redis refresh rotation, auth middleware,
and logout with jti blocklisting.

Intermediate plans 12.1-12.5 exist between Part 1 and Part 2, written
from a read-only security audit
(`gateway/.analysis/code/20261208-120138-security-review.md`):
main.go restructure with config defect fixes, unit testing for every
package (table-driven suites, interface seams for handler tests),
input validation (password/email), auth hardening (rate limiting,
secret strength, atomic refresh rotation, body caps), and deployment
hardening (loopback ports, non-root containers). 12.1 is done; 12.2
is the active phase.

Part 2 (Phases 13-16) is the gateway management UI: a Vuetify SPA in a
new top-level `admin/` directory, talking only to the gateway (backend
services are invisible to it), separate from any future broader
frontend for the backend services. Picks are locked in the Phase 13
decisions doc. Phase 14 builds the gateway foundation first — CORS
middleware with an origin allowlist, admin role with a guard,
Postgres request logs, runtime-mutable settings with live apply
(migrations 000002-000004); Phase 15 scaffolds the app with login;
Phase 16 adds the session lifecycle, management views, and Vitest.

Part 3 (Phases 17-20) is written and parked: OpenAPI route discovery —
backends publish a spec, the gateway syncs routes into Postgres,
routing becomes database-driven, with admin sync endpoints and atomic
engine swap. Phase 17 is its locked decisions document.

Parts 4-6 are decided on paper, picks pending, build order fixed:
Part 4 (Phase 21 decisions) an attack harness — a dual-role program
that fuzzes the gateway as a client and receives proxied traffic
back as a fake backend, with bug-hunter and capacity profiles; Part 5
(Phase 22 decisions) backend channel security — per-backend
off/hmac/encrypt/auto in YAML with negotiation, plus a sidecar proxy
so backends need no code changes; Part 6 (Phase 23 decisions) DoS
protection via client fingerprinting — swarm instances share one
punishment bucket, ladder and shadow mode, validated by the harness.
Each part's build phases get written after its picks lock.

See `../README.md` at the project root for the full plan index.
