# CLAUDE.md

**Working from the `agents` account: read and follow [`docs/regles-agent.md`](docs/regles-agent.md) first** (which branch to start from, what the user expects, deployment and security rules).

## Project Overview

TmuxAtlas is a web dashboard for monitoring and interacting with tmux sessions. Go backend + React/Vite frontend embedded in a single binary. The binary name is `tmuxatlas`.

## Quick Reference

| Task | Command |
|------|---------|
| Build everything | `/usr/bin/make build` |
| Build frontend only | `/usr/bin/make frontend` |
| Run dev server | `/usr/bin/make dev` |
| Run Go binary | `go run . server` |
| Frontend dev server | `cd web && npm run dev` |
| Run Go tests | `go test ./...` |
| Clean build artifacts | `/usr/bin/make clean` |

**Important:** Use `/usr/bin/make` (not `make`) due to a zsh shell function conflict.

## Architecture

- **PTY-based streaming:** Spawns `tmux attach-session` in a PTY per browser connection
- **WebSocket bridge:** Each browser tab gets its own PTY-to-WebSocket bridge
- **Embedded frontend:** Vite builds to `pkg/server/dist/`, Go embeds via `//go:embed`
- **Multi-host:** Star topology with Ed25519 peer identity over HTTP(S)/WebSocket transport

## Project Structure

```
main.go                  # Entry point, urfave/cli v3; called as claude/codex/agy/ai it runs the account launcher first
pkg/
  aiaccounts/            # Account launcher for Claude Code, Codex and Antigravity (`tmuxatlas ai`, shims claude/codex/agy): named profiles in ~/.local/share/ai-accounts, one person per tmux session and per CLI, isolated credentials, AGY mount namespaces, per-person Git identity, login status cache (see docs/comptes-cli.md)
  commands/              # CLI commands (ai, server, agent, agent-setup, bootstrap, doctor, healthcheck, install, notify, pair, peers, update)
  server/                # Chi HTTP server + embedded frontend
  ws/                    # WebSocket hub (broadcast) + PTY terminal bridge
  state/                 # Central state tree with diff-based broadcasting
  tmux/                  # tmux client, PTY, control mode, discovery
  peer/                  # Multi-host peer protocol, manager, PTY relay, session_extras (previews, replies, directories)
  identity/              # ed25519 keypair, peer store, pairing
  toolevents/            # Agent watcher, screen classifier, event tracking, prompt parser and promptoptions
  auth/                  # Passkey auth + session management
  agentcheck/            # Agent installation & hook configuration checks
  activity/              # Activity tracking (sparklines)
  monitor/               # Host monitoring: metrics, services, probes, alerts (`/api/monitor`, disable with TMUXATLAS_MONITOR=off); CLI quotas: Claude usage endpoint, Codex app-server, AGY /usage screen with a generic reader, per-model window scopes (see docs/comptes-cli.md)
  ops/                   # Admin-only ops status read from a shared directory: containers, backups, server security and phone notifications (`/api/ops`, `TMUXATLAS_OPS_DIR`, `TMUXATLAS_NTFY_URL`, see docs/ops.md)
                         #   security.json comes from the root, read-only audit contrib/ops/security-audit.sh (hourly system timer); it must never write a secret value (see docs/securite-serveur.md)
  dockerui/              # Admin-only live Containers view over the Docker Engine API socket: containers (list, stats, logs, inspect, actions, shell in tmux, create from an image), images (list, pull, delete, prune), volumes (list, create, delete) and Compose applications (grouping by labels, start/stop/restart of a whole stack, read-only routes; see docs/applications.md) (`/api/docker/*`, `TMUXATLAS_DOCKER`, `TMUXATLAS_DOCKER_SOCKET`, see docs/ops.md)
  deploy/                # Admin-only deployment of a Compose application from git: fast-forward, image rollback tags, `docker compose build` and `up -d`, verification, rollback, persistent records; background operations through an injectable Runner (`/api/docker/stacks/{project}/deploy*`, `TMUXATLAS_DEPLOY=on`, off by default, see docs/deploiement-applications.md)
  secrets/               # Admin-only vault for application environment variables: each value encrypted with age for the vault key, passphrase unlock held in memory for 10 minutes, dotenv import, apply to a .env file and restart through dockerui, audit trail (`/api/secrets/*`, `TMUXATLAS_SECRETS`, see docs/secrets.md)
  dbbackup/              # Admin-only backups of the databases running in containers (PostgreSQL, MySQL, MariaDB): dump through the Docker exec API of dockerui into gzip files under <data>/db-backups, schedule and retention per database, alerts on a failed scheduled backup, download, guarded restore (`/api/db-backups/*`, same switches as `TMUXATLAS_DOCKER`, restore needs `TMUXATLAS_DB_RESTORE=on`, see docs/sauvegardes-bases.md)
  tuiwatch/              # CLI watch: versions of claude/codex/agy, update notifications, screens no reader understands (agent, dictation, quota, limit messages) kept per CLI version as future test cases (`/api/tui-watch`, Agents page, see docs/veille-cli.md)
  fleethealth/           # Fleet health evaluation
  httpguard/             # HTTP request guards (body limits and deadlines)
  ingress/               # Bounded admission controls for ingress connections
  paths/                 # Config and state directory resolution
  common/                # Command registration, version, logging setup
  socket/                # Unix socket communication
  preferences/           # User preferences
  stats/                 # System statistics
  webpush/               # Browser push notifications
  files/                 # File explorer: list, edit, preview, upload, zip download (`/api/files/*`, every account, disable with TMUXATLAS_FILES=off)
  loops/                 # Improvement loops & quick chats (claude, codex, agy) (`/api/loops/*`, disable with TMUXATLAS_LOOPS=off); proposals mode: a relay of agent+account finds, ranks (1–5), fixes on its own branch, cross-reviews, and waits for the user's decision; several agents work at once, one action per account and per proposal; a model per agent; accepted work merges into the project branch, conflicts resolved by an agent in a separate worktree (see docs/boucles-propositions.md)
  autoloop/              # Autonomous loops, the Loops page (`/api/autoloop/*`, disable with TMUXATLAS_AUTOLOOP=off): Atlas checks for free, scouts of several AI families find and confirm leads, confirmed P1 leads start alone, a coder fixes on its own branch, another family reviews, the user merges; warm sessions per agent and role, a fixed folder per agent, project map, quota-aware scheduling, daily token budget and token ledger (see docs/boucles-autonomes.md)
    experts.json         #   Ready-made experts (a domain, then an expert): mission, what scouts look for, what the reviewer demands, diff rules, skill; text frozen in the loop at creation (see « Experts » in docs/boucles-autonomes.md)
    skills/              #   Expert skills (SKILL.md + references/): context and criteria, not method (docs/skills-charte.md); frozen with the loop, copied into each agent's folder, text in the session header for agents that think little
    agent/               #   One headless action of claude, codex or agy: resume, imposed JSON answer, effort, read-only, tokens and quota readings; parsers tested on real captures (testdata/)
  live/                  # Change notices for the web app: a manager calls Changed(topic) after a write, per-topic counters travel in the state WebSocket metadata (`live`, `live-admin`), open tabs read that topic again instead of polling (see docs/temps-reel.md)
  voice/                 # Browser microphone to PulseAudio virtual mic (`/ws/mic`, enable with TMUXATLAS_VOICE=on)
web/
  src/
    App.tsx              # Main app component
    components/          # Shell, Overview, Inbox, Terminal, WindowTabs, monitoring, files (explorer, editor, Markdown), Brand and shared ui primitives
    hooks/               # Custom hooks (useTerminal, useSessions, useHosts, etc.)
    state/               # Revisioned Hub projection and connection state
    workspace/           # Workspace view model and status helpers
    lib/                 # API clients, host labels and UI helpers; query.ts (shared cache: useData reads, write sends without making the screen wait) and live.ts (reads a topic again when the server announces it)
```

## Code Conventions

### Go
- **Module:** `github.com/LosFurina/tmuxatlas`
- **CLI framework:** urfave/cli v3
- **Command registration:** Commands register via `init()` calling `common.RegisterCommand()`, imported as blank imports in `main.go`
- **Logging:** logrus (`log.WithField(...)`)
- **HTTP router:** chi v5
- **WebSockets:** gorilla/websocket
- **Environment variables:** Prefixed with `TMUXATLAS_` (e.g., `TMUXATLAS_LISTEN`, `TMUXATLAS_PUBLIC_URL`, `TMUXATLAS_HUB`)
- **Testing:** Standard `testing` package, table-driven tests with `t.Run()` subtests. Tests must hold on a busy machine and in any environment: no real clock in an assertion, no millisecond budget, wait for a condition, skip with a reason what cannot run here (see `docs/tests.md`)

### Frontend
- **React 19** with TypeScript (strict mode)
- **Bundler:** Vite 6
- **Styling:** Tailwind CSS 4
- **Terminal:** xterm.js (`@xterm/xterm`)
- **State:** Custom React hooks (no Redux/Zustand); server data goes through `useData` and `write` of `web/src/lib/query.ts` (TanStack Query, no provider), never a hand-written `setInterval` + `fetch` (see docs/temps-reel.md)
- **Dev proxy:** Vite proxies to `http://localhost:7654`
- **Build output:** `../pkg/server/dist` (relative to `web/`)

### Multi-Host & Event Identity

**All tool events must include `Host` and `HostName` fields.** The frontend uses `host` to construct session keys (`host/session`) for URL routing and navigation. Events missing host info will fail to navigate to the correct session in multi-host setups.

- The HTTP handler (`POST /api/tool-event`) stamps `Host`/`HostName` from `PeerMgr.LocalID()`/`LocalName()` automatically.
- Components that record events directly (the agent watcher) must have host identity set via `SetHost()` at startup.
- Frontend session keys follow the format `host/sessionName` for remote sessions, or just `sessionName` for local-only (single host) mode.

### Agent Detection

Agent detection uses multiple layers — see `docs/agent-detection.md` for full details. Key rules:

- Each agent pane keeps one status until it changes: `active`, `waiting`, `completed`, `idle` or `error`. Only `waiting` and `error` can be dismissed.
- The watcher reads every agent pane each 2 seconds and corrects what hooks cannot report. Add real captures to `pkg/toolevents/screen_test.go` when a CLI changes its screen.
- A screen with no positive evidence keeps the last status: never guess.
- When a CLI update changes a screen, the Agents page (Veille des CLI) lists the unread screens with a ready-made test case.
- Unset `TMUX` and set `TMUX_TMPDIR` when running Go tests from inside tmux: `$TMUX` takes precedence, and some tests run `kill-server`.

## Build & Release

- GoReleaser handles multi-platform builds (linux/darwin x amd64/arm64)
- The GoReleaser pre-hook runs `npm ci` and builds the embedded frontend before Go compilation
- Binaries are statically linked and stripped
- Version/commit injected via ldflags
- Pushing a semantic version tag such as `v0.2.0` or `v0.2.0-beta.1` runs CI, creates a draft GitHub Release, uploads signed checksums and SBOMs, and publishes the Release only after every job succeeds
