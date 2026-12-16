# battlesship · Implementation plan

**Status:** v1 · 11 December 2026 · architecture locked, ready to execute phase by phase.

**One line:** a real-time, ranked naval battle game you can play from a terminal (`ssh battlesship.com`) or a browser (`battlesship.com`). Both players share the same match, the same ratings and the same live world, and either side can be on either client.

**Why it exists:** it's a portfolio piece. Every decision below is judged by one question: *will an engineer or a recruiter who spends 90 seconds on it come away impressed, and will one who spends 90 minutes in the repo come away more impressed?*

This plan starts from a checkable definition of launch (§2) and works backwards. Everything that is expensive to change later (identity model, protocol, event log, design tokens, single-binary topology) is decided in §1 and built in Phase 0–2, before any screen, so no later phase has to tear up an earlier one.

---

## 0. The pitch: what someone sees in 90 seconds

1. They open `battlesship.com`. A live bot-vs-bot exhibition plays in the hero, with the bot's **probability heatmap** glowing under the enemy grid. Above it: `● 412 captains online · 61% in a terminal · ≈ 37 battles at sea`, and a ticker of real results ("kestrel (1612) sank vexer's Carrier in 38 shots").
2. Two buttons: **Play in browser** and a copyable **`ssh battlesship.com`**.
3. They click Play and are firing shots within **two clicks and under 10 seconds**, with no sign-up (guest vs. a bot, or vs. a human if the queue has one).
4. They try the terminal version. It is plainly the same product: same palette, same glyphs, same layout, same key bindings, same wording.
5. They open the GitHub repo: architecture diagram, CI badges, ADRs, a deterministic simulation suite that plays 100k matches per CI run, a cross-client end-to-end test (Playwright drives the web player while a Go SSH client plays the other side), a write-up on the rating math, and a "provably fair" write-up.

---

## 1. Decisions at a glance

| Area | Decision | One-line reason | Runner-up (rejected because) |
| --- | --- | --- | --- |
| Topology | **One Go binary** that serves SSH (:2222→22), HTTP + WebSocket (:8080) and embeds the built web app (`go:embed`) | One process owns all live state, so a terminal player and a browser player meet in the same in-memory hub with zero brokers. One deploy artifact. This is the architecture's headline. | Separate SSH and web services + Redis/NATS pub-sub (more moving parts, nothing gained at this scale; documented as the scale-out path in an ADR) |
| Backend language | **Go** (latest stable, pinned via `toolchain` in go.mod; local is 1.24.3, upgrade first) | The best SSH-app ecosystem is Go-only (Charm); goroutine-per-match actors fit the domain; you already ship Go (zugzi-api, zli) | Rust + russh/ratatui (weaker SSH-app story, slower to iterate) |
| SSH server | **Wish v2** (`charm.land/wish/v2`) on gliderlabs/ssh | The standard for SSH apps (terminal.shop, pico.sh); middleware for rate limiting, active-terminal checks and Bubble Tea sessions; v2 passes the client's env/color profile to Bubble Tea | Raw `x/crypto/ssh` (re-implementing PTY/session plumbing) |
| TUI | **Bubble Tea v2 + Lip Gloss v2 + Bubbles v2** (`charm.land/...`, released Feb 2026) | The Elm architecture maps 1:1 onto a React client consuming the same protocol; v2 brings a better renderer, mouse and keyboard enhancements | tview (imperative, looks dated) |
| Web client | **React 19 + Vite + TypeScript (strict)**, static SPA embedded in the binary; **TanStack Router** (typed routes) + **TanStack Query** (REST); a hand-written `useSyncExternalStore` store for the WebSocket | What recruiters read fluently; your strongest stack; a static SPA keeps the one-binary story | Next.js (needs its own server, which breaks the single-binary topology) |
| Styling | **CSS Modules + CSS custom properties generated from `design/tokens.json`**. No Tailwind. | The look is a *character grid*: every panel is sized in `ch` and aligned the way a terminal is. Hand-written CSS on shared tokens is what makes web and TUI look like siblings. | Tailwind (fights the cell grid; tokens would live in two places) |
| Realtime transport | **WebSocket** via `github.com/coder/websocket`; JSON envelopes, versioned, `seq`-numbered | Bidirectional, simple, debuggable in devtools; JSON is fine at turn-based message rates | gRPC-web / protobuf (tooling weight for no measurable gain; JSON + generated TS types gives the same type safety) |
| Protocol types | **Go structs are the single source of truth**; `cmd/gen` emits `web/src/proto/gen.ts` (discriminated unions + type guards). CI fails if the generated file is stale. | One definition, zero drift between server and web client | Hand-maintained TS types (drift guaranteed) |
| Client parity | The **TUI is a protocol client too**: it talks to the hub through the same `Client` interface the WebSocket adapter uses (in-process, no serialization) | The terminal and the web can't diverge in behaviour, because they consume identical messages. Bots use the same interface as well. | TUI calling game internals directly (two code paths, two sets of bugs) |
| Database | **Neon Postgres** (Frankfurt, matches the Fly region) + **pgx v5 + sqlc + goose** (migrations embedded, run on boot) | Real Postgres, free tier, you already use Neon; sqlc gives typed queries without an ORM | Fly Managed Postgres (≈$38/mo floor); SQLite on a Fly volume (fine technically, but pins the app to one volume and makes backups your problem) |
| Hosting | **Fly.io**, one `shared-cpu-1x` 512 MB machine in `fra`, `auto_stop_machines = off`, **dedicated IPv4** ($2/mo) | SSH needs raw TCP on port 22, and Fly's shared IPv4 is HTTP-only. Fly's own proxy uses port 22 inside the VM, so the app listens on 2222 and Fly maps 22→2222. | Hetzner VPS (cheaper, but you own patching, TLS and backups) |
| Domain | **battlesship.com** (`ssh battlesship.com` still reads like a command, which is the pitch) | — | battlesship.sh (not bought) |
| Rating | **Glicko-2**, written in-house (~200 lines), updated after every game (Lichess-style), start 1500 / RD 350 / σ 0.06 / τ 0.5, shown as **"Rating"** with a provisional `?` while RD > 110. Checked against the worked example in Glickman's paper. | It's "ELO like chess" done the way modern chess sites do it (chess.com and Lichess both use Glicko): new players converge fast and rust is modelled. Writing it in-house makes a good docs/rating.md. | Plain Elo (no uncertainty, so new accounts swing wildly or never move); a library (the Go ones are stale and disagree on parameters) |
| Fairness | **Server-authoritative + SHA-256 fleet commitments**: at battle start each player gets `H(layout‖salt)` for the opponent's fleet; on game end the layout and salt are revealed and both clients verify the hash (WebCrypto / Go) and show "✓ fleet verified" | The client never receives hidden ships (no cheating by reading the socket), and the server can't move ships mid-game without being caught. It's an easy thing to explain and show off. | Plain trust-the-server |
| Identity | Accounts own **many credentials**: SSH public keys, GitHub OAuth, and **"sign in with your terminal"** link codes in both directions. Guests can play casual and bot games with no account. | Zero passwords anywhere; terminal users never fill in a form; one account plays from either client | Email + password (friction, and a credential store to protect) |
| Bots | Three in-house AIs that join through the normal `Client` interface: **Dinghy** (random), **Sonar** (hunt/target + parity), **Kraken** (probability density, and it biases toward *your* historical placement heatmap) | Fixes the empty-lobby problem; gives the hero something to show; produces benchmark numbers for the README | None |
| Observability | `log/slog` JSON logs, Prometheus `/metrics` (private, scraped by Grafana Cloud free), Sentry (Go + React), public `/status` page | Shows production maturity, and you'll know when something breaks before a recruiter sees it | OpenTelemetry tracing (useful but low value for one process; ADR notes when it would be worth adding) |
| Testing | Go unit + property + **fuzz** tests; **deterministic simulation** of the hub (seeded RNG, fake clock, injected disconnects); **information-leak assertion**; teatest golden snapshots for the TUI; Vitest; Playwright; **cross-client e2e** (web vs. SSH in one test); a load "swarm" | These are the strongest engineering signals in the repo, and each one guards a real failure mode | — |
| License | MIT | Portfolio, open source | — |

### 1.1 Things deliberately *not* built (and why)

- **Free-text chat.** It needs moderation. Use **quick emotes** instead (`gg`, `nice shot`, `close one`, `o7`, `🫡`), shown identically on both clients.
- **Horizontal scaling.** One machine comfortably holds tens of thousands of idle connections. The ADR documents the path: sticky SSH by IP plus a NATS hub bus. Being honest about scale is itself a good signal.
- **Native mobile apps.** The web client is mobile-first responsive.
- **Passwords and email.** Not needed. If a magic link is ever wanted, it's an additive credential type.

### 1.2 Legal note

"Battleship" is a Hasbro trademark. "battlesship" is a distinct pun name, the game mechanics aren't protectable, and the project is non-commercial. To stay clean: no Hasbro art or wording, the fleet uses generic names (Carrier, **Dreadnought**, Cruiser, Submarine, Destroyer), and the footer says "Not affiliated with Hasbro."

---

## 2. Definition of launch (checkable)

Launch means every line below is true in production, verified by a script or a test where possible:

1. `ssh battlesship.com` from macOS Terminal, iTerm2, Ghostty, Windows Terminal and a Linux VT shows the branded screen within **1 s** on a normal connection. The host key fingerprint matches the one published on the website and in the DNS SSHFP record.
2. A brand-new terminal user is **firing at a bot within 10 s** without creating anything. Pressing `c` lets them claim a callsign, which binds their SSH key to a new account.
3. A brand-new web visitor is **firing at a bot within two clicks**. They can sign in with GitHub, or with their terminal: the page shows `ssh battlesship.com login K7Q-2MX`, the user runs it, and the browser signs in by itself within 1 s.
4. A web player and an SSH player can (a) meet through ranked matchmaking, (b) meet through a room code (`ssh battlesship.com join XK4P` ↔ `battlesship.com/r/XK4P`), (c) finish the game, and (d) both see the same Glicko-2 rating change.
5. A player who starts a game in the terminal can open the web app on the same account mid-game and **take over** that game; the terminal shows "Continued in browser". The reverse works too.
6. Killing a client mid-game (closing the tab, `kill -9` on `ssh`) and reconnecting within the player's remaining clock resumes the exact state. A **server deploy mid-game** loses no game: clocks freeze for the downtime and clients reconnect and resume.
7. Neither player's client, nor any spectator's, ever receives an unrevealed ship coordinate. An automated assertion enforces this across 100k simulated matches in CI.
8. At game end both clients show "✓ fleet verified" after checking the commitment hash locally.
9. Leaderboard (Classic and Salvo), profiles (rating graph, accuracy, shot and placement heatmaps, recent games) and replays with permalinks work on both clients. `ssh battlesship.com top --json | jq` works.
10. The online counters, live games list, spectating and results ticker update in real time on both clients. Bots are never counted as online players.
11. A shared replay or profile link pasted into Slack, X or WhatsApp shows a generated OG image of the final boards.
12. A load test of **5,000 concurrent clients (2,500 matches, half SSH and half web) on the production machine size** keeps p99 move-to-opponent latency under 100 ms server-side, with no errors. The README publishes the numbers.
13. Lighthouse on the landing page: Performance ≥ 95 and Accessibility = 100. The board is fully playable by keyboard and announces shots to screen readers.
14. The README has a 20-second terminal GIF (generated by VHS in CI), a web screen capture, an architecture diagram, and links to docs/rating.md, docs/fairness.md, docs/protocol.md and the ADRs.
15. Uptime monitoring and Sentry alerts are live, and the deletion page lets a user export their data or delete their account (GDPR: you are in the EU).

---

## 3. Pre-mortem: how this fails to impress, and what prevents it

| Failure | Prevention (and where in the plan) |
| --- | --- |
| The visitor lands on an empty, dead lobby | Bots, a 24/7 exhibition match in the hero, quick-match falls back to a bot after 20 s with a clear label, honest counters (P2, P7) |
| The recruiter is on a phone, or their network blocks port 22 | The web client is first-class and mobile-first. The SSH copy button explains the port 22 requirement. (P4) |
| The site is down when they visit | Uptime alerts, rehydrating restarts, `/status`, migrations that can't brick a boot (P8) |
| It looks like a generic AI template | Single design SSOT, a specific art direction ("sonar terminal"), screen mocks done before code, `unslop`/design pass (P0, P4) |
| The two clients drift apart visually | Tokens, glyphs and copy are generated into both; teatest goldens and Playwright screenshots in CI (P0, P3, P4) |
| An offensive callsign lands on the leaderboard | Callsign rules + denylist + report button + `ssh battlesship.com admin` ban/rename (P5, P8) |
| A handle with escape sequences hijacks someone else's terminal | Handles are `^[a-z][a-z0-9_-]{2,15}$`, and every externally sourced string is sanitized again before rendering in the TUI. Fuzz test. (P5) |
| The SSH "unknown host key" prompt scares people | The host key stays stable across deploys (stored as a secret), with an SSHFP record and the fingerprint printed on the site (P0, P9) |
| Windows/old terminals render glyphs badly | Every glyph has an ASCII fallback in tokens; `ssh battlesship.com -t ascii` and auto-detection via `TERM`/color profile (P3) |
| Rating farming with alt accounts | Rated games need two accounts at least 24 h old; at most 3 rated games per pair per day; aborted games (fewer than 2 shots each) are unrated (P6) |
| The repo looks messy or over-engineered | ADRs explain every non-obvious choice; standard Go layout; no dead code; CI green on main; small focused packages (all phases) |
| Neon cold start makes the first page slow | Hot read paths (leaderboard, counters) are served from memory (P6, P7), and games never wait on the database to start. A 4-minute heartbeat would keep the compute awake around the clock, which may exceed the free plan's compute allowance; decide in P8 with the measured cold start |
| Costs run away | One machine, Neon free tier, per-IP connection caps, hard max sessions (P8) |

---

## 4. Game design (locked)

### 4.1 Rules

- 10×10 grid. Fleet: **Carrier 5, Dreadnought 4, Cruiser 3, Submarine 3, Destroyer 2** (17 cells).
- Placement: horizontal or vertical, in bounds, no overlap; touching is allowed (classic). Phase lasts **60 s**, simultaneous. `a` auto-places (a random valid layout); on timeout the fleet is auto-placed.
- **Classic:** players alternate, one shot per turn. A hit does *not* grant another shot (keeps turns symmetric for rating). The first to sink all 17 cells wins.
- **Salvo:** each turn you fire as many shots as you have ships afloat, then the results come back together.
- **Chess clock** (the twist that fits a chess-site veteran): each player has a time bank, which only runs on your turn. Time controls: **Blitz 2+1**, **Rapid 5+3** (minutes + seconds of increment). Flag fall = loss. Placement time is separate. A player with no ships hit or sunk can't flag-win; the other side still loses on time, but the game is unrated if fewer than 2 shots each.
- **Abort:** if a player never fires in the first 30 s of battle, the game is aborted (unrated), as on chess sites.
- **Resign:** confirmation required (`r` then `y`).
- Rating pools: **Classic** and **Salvo**, each with a rating per player (like bullet/blitz on a chess site). Time control doesn't split pools.

### 4.2 Match state machine

`Waiting → Placement → Battle → Finished(reason)`, where the reason is one of `sunk | resign | timeout | abandon | abort`.
Every transition and every shot is an **event** (`match_events`, append-only, `seq` per match). A match's state is *always* a fold over its events. That is what makes replays, reconnect, spectating and crash recovery all the same code.

### 4.3 Connection model

- A match belongs to **accounts** (or guest identities), never to connections.
- A player can have several attached clients. The newest attach becomes the **controller**; the others become read-only and show "Continued in browser/terminal".
- A disconnected player's clock keeps running. If it runs out, they lose (`abandon`). The opponent sees "vexer disconnected · 1:42 on their clock".

### 4.4 Bots

| Bot | Algorithm | Mean shots to sink a fleet (measured in P1, docs/bots.md) |
| --- | --- | --- |
| Dinghy | uniform random over unshot cells | 95.5 |
| Sonar | hunt (checkerboard parity) / target (stack adjacent cells after a hit, infer orientation) | 53.3 (stronger than the ~60–65 guess: parity follows the smallest ship left) |
| Kraken | probability density: enumerate every legal placement of remaining ships consistent with known hits and misses, shoot the max-density cell; target mode weights hit-adjacent placements; placement uses anti-density (avoids common human spots); against a known player, their placement history (Phase 6: needs stored placements) | 44.5 |

`cmd/botbench` runs N seeded games per pairing and prints a table that goes in the README. Bots get fixed display ratings calibrated from these runs. **Games against bots are always unrated.**

---

## 5. Architecture

```
                         ┌──────────────────── battlesship (one Go process) ─────────────────────┐
  ssh battlesship.com ──▶ │ ssh/ (Wish v2) ──▶ tui/ (Bubble Tea v2) ──┐                           │
                         │                                            │  Client interface         │
  browser ──── HTTPS ──▶ │ httpapi/ (REST, OAuth, OG, static web/)    ├──▶ hub/ ──▶ match/ (actor │
          └─── WSS ────▶ │ ws/ (coder/websocket, JSON) ──────────────┘    lobby,     per match)  │
                         │                                   bot/ ──────▶ presence,     │        │
                         │                                                 queue        ▼        │
                         │  rating/  game/ (pure rules)  proto/ (SSOT types)   store/ (pgx+sqlc)  │
                         └──────────────────────────────────────────────────────────┬─────────────┘
                                                                                    ▼
                                                                          Neon Postgres (fra)
```

### 5.1 Packages (`internal/`)

| Package | Owns | Depends on |
| --- | --- | --- |
| `game` | Board, Fleet, Layout validation, Shot resolution, Classic/Salvo rules, canonical layout encoding. **Pure, no I/O, no time.** | — |
| `rating` | Glicko-2 math, provisional rules | — |
| `clock` | `Clock` interface (real + fake), chess-clock bank logic | — |
| `proto` | Every client↔server message type, envelope, version, redaction helpers | `game` |
| `match` | Match actor: one goroutine, inbox channel, state = fold(events), timers via `clock`, commitments, emits per-viewer redacted messages | `game`, `proto`, `clock`, `rating` (port) |
| `hub` | Lobby, presence counters, matchmaking queue (rating window widens over time), room codes, spectator fanout, client registry, rehydration on boot | `match`, `proto` |
| `bot` | Dinghy/Sonar/Kraken as `Client` implementations | `game`, `proto` |
| `store` | sqlc queries, migrations, transactions (match finalize + rating update in **one** tx) | — |
| `auth` | Accounts, credentials, web sessions, link codes, GitHub OAuth, SSH key lookup, callsign rules | `store` |
| `ssh` | Wish server, middleware chain, non-interactive commands (`login`, `join`, `top`, `stats`, `watch`, `admin`) | `tui`, `hub`, `auth` |
| `tui` | Bubble Tea models per screen, rendering from `design` tokens | `proto`, `design` |
| `ws` | WebSocket adapter (auth from cookie, origin check, ping/pong, backpressure) | `hub`, `proto` |
| `httpapi` | REST (`/api/v1/...`), OAuth callbacks, OG images, SPA serving with per-route meta injection, `/metrics`, `/healthz` | `store`, `auth`, `og` |
| `og` | PNG rendering of boards/profiles with embedded font and token palette | `design`, `game` |
| `design` | **Generated** Go: colors (with 256/16 fallbacks), glyphs (with ASCII fallbacks), copy strings | — |
| `obs` | slog setup, Prometheus collectors, Sentry | — |

`cmd/battlesship` (the server), `cmd/gen` (TS types + tokens + copy), `cmd/botbench`, `cmd/swarm` (load test), `cmd/simulate` (deterministic simulation runner).

### 5.2 Protocol (docs/protocol.md)

Envelope: `{ "v": 1, "t": "match.shot", "seq": 41, "d": { ... } }`

- Server→client: `hello` (identity, server time, protocol version), `presence` (online/terminal share/at sea/queue, sent at most every 2 s), `lobby.games`, `ticker`, `queue.status`, `match.snapshot` (full redacted state for this viewer), `match.event` (deltas: `placed`, `battle_started` + commitment, `shot`, `sunk`, `turn`, `clock`, `emote`, `controller_changed`, `finished` + reveal + rating deltas), `error`, `toast`.
- Client→server: `queue.join{mode,tc}`, `queue.leave`, `room.create`, `room.join{code}`, `place.submit{layout}`, `fire{cells}`, `resign`, `emote{id}`, `spectate{matchId}`, `resume{matchId,lastSeq}`, `ping`.
- **Resume:** the client sends `lastSeq`; the server replays the missing events or, if the gap is too big, sends a fresh snapshot.
- **Clock sync:** every clock message carries `serverNow` and the remaining ms; clients estimate offset from `ping` RTT and render a smooth local countdown. The server is the only judge of flag fall.
- **Redaction is a function at one choke point:** `match.viewFor(viewer)` is the only way events leave the actor. This is what the leak test (P2) targets.

### 5.3 Data model (migrations/0001_init.sql)

```
accounts        id uuid pk, handle citext unique, created_at, github_id bigint unique null,
                is_admin bool, banned_at, deleted_at
ssh_keys        fingerprint text pk (SHA256), account_id fk, public_key text, comment, created_at, last_used_at
web_sessions    id_hash bytea pk, account_id fk, created_at, expires_at, last_seen_at, user_agent
link_codes      code text pk, direction ('web_to_ssh'|'ssh_to_web'), account_id null, web_session_hash null,
                expires_at (2 min), consumed_at
ratings         (account_id, pool) pk, rating, rd, vol, games, wins, losses, updated_at
rating_history  account_id, pool, match_id, rating, rd, at
matches         id text pk (8-char base32), pool, time_control, rated, status, created_at, started_at, ended_at,
                p1_account, p2_account (null for guests/bots), p1_label, p2_label, p1_client, p2_client
                ('ssh'|'web'|'bot'), winner (1|2|null), end_reason, p1_commit, p2_commit,
                p1_rating_delta, p2_rating_delta
match_events    (match_id, seq) pk, at, kind, payload jsonb        -- includes hidden data; never sent raw
reports         id, reporter, target_account, reason, created_at, resolved_at
```

Indexes: `ratings(pool, rating desc) where rd < 110`, `matches(status)`, `matches(p1_account, ended_at desc)`, the same for p2, `match_events(match_id, seq)`.

### 5.4 Identity flows

- **SSH, known key:** the public key callback looks up the fingerprint → account → straight to the main menu ("Welcome back, kestrel").
- **SSH, unknown key:** guest mode immediately, with "press `c` to claim a callsign". Claiming creates the account and binds the key. A client with no key at all gets guest-only mode via keyboard-interactive auth.
- **Web guest:** a signed guest cookie gives a guest identity that can play casual and bot games.
- **GitHub OAuth:** creates or attaches an account. It then fetches `https://github.com/<login>.keys` and offers "Link these 2 SSH keys?", so the terminal knows you with zero further steps.
- **Sign in with your terminal (web → SSH):** the web page shows `ssh battlesship.com login K7Q-2MX`. The command, authenticated by key, marks the code; the waiting browser's WebSocket gets `hello` with the account and the cookie session is upgraded.
- **Open in browser (SSH → web):** pressing `w` in the TUI shows a **QR code** (rendered with half-block characters) and a short URL carrying a single-use, 2-minute token.
- **Extra keys:** a signed-in web user can add keys through the same `login` flow from another machine.
- Sessions: an opaque random 32-byte token in an `HttpOnly; Secure; SameSite=Lax` cookie, stored hashed. CSRF token on state-changing REST calls. The WebSocket checks Origin.

---

## 6. Design system: "sonar terminal"

The goal is that the web is **the terminal version, given a higher-resolution display**. The two share four things, each generated from one source:

1. **Palette** (`design/tokens.json` → `internal/design/colors_gen.go` + `web/src/styles/tokens.css`). Every color gives truecolor, an ANSI-256 index and an ANSI-16 fallback.

   | Token | Hex | Use |
   | --- | --- | --- |
   | `abyss` | `#0A1020` | background (the TUI paints it full-screen so the user's theme doesn't change the look) |
   | `hull` | `#111A2E` | panels |
   | `grid` | `#1E2A44` | borders, grid |
   | `swell` | `#2B3B5C` | water dots |
   | `foam` | `#C8D3E6` | text |
   | `mist` | `#6B7A99` | secondary text |
   | `sonar` | `#5EF2C2` | brand accent, cursor, your turn |
   | `flare` | `#FF5D5D` | hit |
   | `ember` | `#FF9F43` | sunk |
   | `spray` | `#8AA4D6` | miss |
   | `brass` | `#FFD166` | rating gains, medals |

2. **Glyphs** (tokens `glyphs`, each with an ASCII fallback): water `·` (`.`), ship `■` (`#`), miss `○` (`o`), hit `✕` (`x`), sunk `▓` (`%`), cursor `[ ]`, online `●`, at-sea `≈` (`~`), clock `◔` (`@`), mark `◈` (`#`). Every Unicode glyph must be one cell wide and present in the subsetted web font; `make gen` and a web test enforce both (emoji-presentation characters like ⚓/⏱ render two cells wide in many terminals, so they are banned). The web renders **the same glyphs** in its monospace font, larger, with animation layered on top.
3. **Layout grid:** the TUI is designed at **80×24**. The web uses the same panels, same order, same titles ("YOUR WATERS", "ENEMY WATERS"), the same box-drawing borders (CSS reproduces rounded `╭╮╰╯` corners via 1px borders + radius aligned to `1ch`), and sizes in `ch`/`lh` units.
4. **Copy and key hints** (`design/copy.json` → Go + TS): every status line, error and toast ("Direct hit. Something big is under there.") is shared, and the **footer help bar uses identical key bindings on both** (`←↑→↓`/`hjkl` aim, `⏎` fire, `r` rotate/resign, `a` auto-place, `e` emote, `?` help). The web accepts the same keys. This also sets up Spanish later.

**Type:** web body and grids use **JetBrains Mono** (OFL); display headings use **Departure Mono** (OFL, pixel-ish, the "sonar" feel). Self-hosted, subset, `font-display: swap`, preloaded.

**Motion** (CSS, respects `prefers-reduced-motion`): a radar sweep across the enemy grid while waiting; a shot "splash" ripple (the TUI plays the same as character frames `◌ ○ ◎ ●`); a sink animation turning a ship's cells to `▓` one by one, in sync on both clients; a brass count-up on rating change. **Sound** (web, off by default): synthesized in Web Audio (sonar ping, thud, sink rumble), no audio files.

**Battle screen, the canonical mock (80×24)** that both clients implement:

```
 ◈ battlesship   classic · rated · 2+1               ● 412 online  ≈ 37 at sea
 ╭─ YOUR WATERS ─────────╮ ╭─ ENEMY WATERS ────────╮ ╭──────────────────────╮
 │   A B C D E F G H I J │ │   A B C D E F G H I J │ │ ▸ kestrel   1612     │
 │ 1 · · ■ ■ ■ ■ ■ · · · │ │ 1 · · · ○ · · · · · · │ │   ◔ 01:41            │
 │ 2 · · · · · · · · ○ · │ │ 2 · ○ · · · · ✕ · · · │ │                      │
 │ 3 · ■ · · ✕ · · · · · │ │ 3 · · · · · · ✕ · · · │ │   vexer     1587?    │
 │ 4 · ■ · · · ○ · · · · │ │ 4 · · ○ · · ·[ ]· · · │ │   ◔ 01:58            │
 │ 5 · ■ · · · · · · · · │ │ 5 · · · · · · · · ○ · │ ├─ THEIR FLEET ────────┤
 │ 6 · · · · ■ ■ ■ ■ · · │ │ 6 · · · · · · · · · · │ │ Carrier     ■■■■■    │
 │ 7 · ○ · · · · · · · · │ │ 7 ▓ ▓ ▓ · · · ○ · · · │ │ Dreadnought ■■■■     │
 │ 8 · · · ■ ■ · · · · · │ │ 8 · · · · · · · · · · │ │ Cruiser     ▓▓▓ sunk │
 │ 9 · · · · · · · · ○ · │ │ 9 · · · ○ · · · · · · │ │ Submarine   ■■■      │
 │10 · · · · · · ■ ■ ■ · │ │10 · · · · · · · · · · │ │ Destroyer   ■■       │
 ╰───────────────────────╯ ╰───────────────────────╯ ╰──────────────────────╯
  ▸ G3: direct hit. Something big is under there.
  ←↑→↓ aim   ⏎ fire   e emote   r resign   ? help
```

Larger terminals (≥ 120×36) switch to "big boards" (4×2 character cells). On the web, below 900 px the boards stack and firing is **tap to aim, tap Fire** (two steps, so no misfires).

All screens are mocked in `design/screens.md` in P0 **before** any UI code: splash/menu, guest/claim, queue, placement, battle, game over + verify, spectate, leaderboard, profile, replay, help, link/login, admin.

---

## 7. Phases

Each phase ends green in CI and leaves `main` deployable. Every phase updates the docs it touches (README, ADRs, docs/*.md) in the same PR.

### Phase 0 · Foundations

- Repo layout (§5.1), go.mod with toolchain pin, `Makefile`/`justfile` (`dev`, `test`, `gen`, `lint`, `sim`, `e2e`), golangci-lint config, Biome for web, `.editorconfig`, MIT LICENSE, CODEOWNERS.
- `web/` scaffold: Vite + React 19 + TS strict + TanStack Router/Query + Vitest + Playwright; build output embedded by `cmd/battlesship`. A dev proxy lets `vite dev` and the Go server run together with hot reload (`air` for Go).
- `design/tokens.json`, `design/copy.json`, `cmd/gen` → Go + TS + CSS outputs; CI `gen-check` job fails on a stale diff.
- `design/screens.md` with all screen mocks (§6).
- `docs/adr/0001-single-binary.md` … `0006` (single binary, Glicko-2, commitments, TUI-as-client, JSON protocol, Neon).
- GitHub Actions: `lint`, `test` (with `-race` and a Postgres service container), `gen-check`, `web` (typecheck, Vitest, build), `e2e` (later), `deploy` (on tag).
- Fly app `battlesship` in `fra`; `fly.toml` with the HTTP service (80/443, TLS) + a raw TCP service (external 22 → internal 2222, `handlers = []`); dedicated IPv4; `min_machines_running = 1`, auto-stop off; `/healthz` check; a persistent Ed25519 host key in the `SSH_HOST_KEY` secret.
- **Exit:** a hello-world binary is deployed. `ssh battlesship.com` prints a branded line using generated tokens, `https://battlesship.com` serves the SPA shell with the same colors, and CI is green.

### Phase 1 · Game engine, rating, bots (pure Go)

- `game`: types, layout validation, shot resolution, Classic + Salvo, canonical encoding, commitments `SHA256(encode(layout) ‖ salt32)`.
- Tests: table tests; property tests (any random valid layout has 17 cells; shots are idempotent-rejected; the game always ends within 100 shots); **fuzz** `FuzzValidateLayout`, `FuzzDecodeLayout`.
- `rating`: Glicko-2 per the paper. A test reproduces Glickman's worked example (1500/200 → 1464.06/151.52, σ 0.05999) to 2 decimals. Provisional threshold.
- `clock`: fake + real; chess-clock bank with increment. Tests for flag fall at boundaries.
- `bot`: Dinghy, Sonar, Kraken. `cmd/botbench` with a seeded 10k-game round robin; tests assert mean shots within the bands in §4.4.
- **Exit:** `go test ./internal/game/... ./internal/rating/... ./internal/bot/...` green; botbench table committed to `docs/bots.md`; Kraken under 50 mean shots.

### Phase 2 · Protocol, hub, match actor, persistence, simulation

- `proto` types + `cmd/gen` TS output (discriminated union + guards).
- `match` actor: inbox, fold-from-events, timers, abort/flag/abandon, controller handoff, per-viewer redaction (`viewFor`), commitments and reveal.
- `hub`: presence, queue (rating window ±50, widening by 25 every 5 s, bot fallback at 20 s for quick play only, never for ranked), room codes (4 chars, unambiguous alphabet), spectators, rehydrate unfinished matches from `match_events` on boot with clocks credited for downtime.
- `store`: migrations, sqlc, `FinalizeMatch` = one transaction (status, rating rows, history, deltas).
- `cmd/simulate`: N matches with seeded RNG + fake clock + random disconnects/reconnects/duplicate messages/out-of-order resumes/simulated restarts. Invariants checked after every step: every match terminates; event folds are deterministic (replaying the events reproduces the state hash); **no message to a non-owner contains an unrevealed ship cell** (the leak assertion inspects every outgoing message); rating rows equal a recomputation from history.
- **Exit:** 100k simulated matches pass in CI (fixed seed plus one random seed printed for reproduction); `-race` clean; restart-rehydration test passes.

### Phase 3 · SSH client (TUI)

- Wish v2 server with middleware: logging, rate limiter (per IP), max sessions per IP (5) and globally, idle timeout (30 min), active-terminal requirement for interactive sessions; non-interactive commands are routed separately.
- Bubble Tea screens per `design/screens.md`: splash (animated wordmark), menu, guest/claim callsign, queue, placement (cursor, `r` rotate, `a` auto, mouse drag), battle (keyboard + **mouse click to fire**), game over + "✓ fleet verified", spectate, help. Resize-aware, 80×24 minimum with a polite "make me bigger" screen, big-board mode, ASCII mode.
- Non-interactive commands: `login <code>`, `join <code>`, `top [classic|salvo] [--json]`, `stats <handle> [--json]`, `watch` (live ticker stream).
- Tests: teatest golden snapshots per screen at 80×24 and 120×36, in color and ASCII; a Go SSH client integration test (`x/crypto/ssh`) that plays a full game against a bot.
- **Exit:** two terminals can play each other through a room code against the deployed server, and a guest can play Kraken.
- *Shipped (v0.0.4) without:* the animated splash (the menu opens directly), mouse drag placement (click and keys only), and the `top`/`stats` commands, which move to Phase 6 with the data they show.

### Phase 4 · Web client

- WebSocket client with backoff, resume by `lastSeq`, clock offset; a store via `useSyncExternalStore`; typed router.
- Screens mirror the TUI: landing (live exhibition hero with Kraken's heatmap, counters, ticker, copy-ssh button), play menu, queue, placement (drag, rotate, auto), battle, game over + verify (WebCrypto SHA-256), spectate. Mobile layout. Keyboard bindings identical to the TUI.
- Accessibility: the board is a `grid` role with roving tabindex, cell labels ("G3, hit"), an `aria-live` log of shots, visible focus, reduced motion. axe in Playwright.
- Visual tests: Playwright screenshots of each screen (desktop + mobile).
- **Cross-client e2e:** a Playwright test starts the server, opens a room in the browser, and a Go SSH test client joins and plays; both sides assert the same final state and rating deltas. This test is named in the README.
- Design pass: run the screens against the mocks, then the `unslop`/frontend-design review, then fix.
- **Exit:** web ↔ SSH matches work in production; Lighthouse ≥ 95/100; e2e green in CI.
- *Shipped (v0.0.5) without:* Kraken's live heatmap hero and the ticker on the landing page (Phase 7, with the live layer), drag placement (keys, click and auto only), and the `unslop`/frontend-design pass, which moves to Phase 8 hardening.

### Phase 5 · Identity

- Callsign claim (SSH + web), rules, denylist, reserved words, sanitization of every externally sourced string at render time in the TUI (fuzz test feeding escape sequences).
- GitHub OAuth (state + PKCE), the GitHub key import offer, sign-in-with-terminal and open-in-browser (QR) flows, key management page, sessions page (revoke), sign-out everywhere.
- Account export (JSON) and deletion (games stay, anonymized as "deleted captain").
- **Exit:** every flow in §5.4 works end to end in an e2e test; deleting an account leaves no PII.
- *As built (v0.0.6):* after `login CODE` the browser polls `/api/v1/me` every 1.5 s and reconnects its socket, rather than the server pushing a new `hello`. CSRF protection is the `X-Battlesship: 1` header plus a same-origin check on every POST, with SameSite=Lax cookies. The GitHub key offer is held in server memory for ten minutes, so a deploy in between drops it. GitHub sign-in stays off until its OAuth app is configured. The tests are `web/e2e/identity.spec.ts` (every flow, with a fake GitHub), `internal/server/identity_test.go` and `internal/store/identity_test.go` (the no-PII scan after deletion).

### Phase 6 · Ranked, leaderboards, profiles

- Ranked queue per pool/time control; anti-farming rules (§3); abort rules; rating deltas shown on both clients with the brass count-up.
- Leaderboard: per pool, listed only when RD < 110 and 10+ games, in-memory cache refreshed on every finalize.
- Profile (web + `stats` command + TUI screen): rating graph (web: SVG; TUI: braille sparkline), W/L, accuracy, mean shots to win, **first-shot heatmap** and **placement heatmap** (web: tinted grid; TUI: shaded blocks `░▒▓█`), recent games.
- Replays: `/g/<id>` scrubber (web) and `ssh battlesship.com replay <id>` (TUI) built from the event fold, with both fleets visible after the end.
- **Exit:** a seeded scenario of 50 accounts playing 500 rated games produces leaderboards and profiles that match an independent recomputation.
- *As built (v0.0.7):*
  - The exit test is `internal/store/stats_test.go` › `TestSeededScenario`, on both stores. Its games include resignations, unrated games and runs of rematches past the pair limit.
  - Anti-farming is checked inside `Finish`, after both rating rows are locked, so two games between one pair cannot race past the limit. The day is a rolling 24 hours. `Finish` returns the stored result, so the players see the same rated or unrated verdict the record keeps; the simulator caught that mismatch.
  - The ranked queue refuses accounts under a day old with a message, rather than playing a game that ends unrated.
  - Profile statistics cover the latest 200 games.
  - The leaderboard cache is dropped on every finish, rename and deletion, then rebuilt on the next read.
  - The brass count-up runs on the web only. The terminal shows the new rating and delta without animation.

### Phase 7 · The live layer and shareability

- Presence counters with terminal/web split, live games list, spectating with spectator counts, results ticker, the 24/7 exhibition match (Kraken vs. Sonar, restarted forever, labelled "exhibition").
- Kraken heatmap overlay for spectators of bot games.
- OG images: `/og/g/<id>.png`, `/og/p/<handle>.png`, rendered in Go with the palette and font and cached. The SPA HTML is served with per-route `<meta>` injected by Go for crawlers.
- Quick emotes on both clients.
- **Exit:** pasting a replay link into Slack shows the board image; the counters match `/metrics`.
- *As built (v0.0.8):* `lobby.games` (sent on change, at most every 2 s), `ticker` (the last 8 results on connect, then each one; aborts and the exhibition are left out), client `emote` (fixed list `gg glhf nice oops wow`, one per 2 s per seat, relayed and never stored), `spectate ""` stops watching. The exhibition is never stored and not counted at sea; it restarts 15 s after it ends (`EXHIBITION=off` disables it). Kraken's heat goes to spectators only, through `match/view.go`, as `heat` on snapshots and volleys. `/metrics` listens on `METRICS_ADDR` (`:9091`), private, and is scraped by Fly's managed Prometheus (`[metrics]` in fly.toml); the hub gauges are read on scrape, so they are the same numbers players see. OG images use Go Mono (`shortcut:` in `internal/og`) because the site font ships only as woff2; they are cached in memory (games forever, profiles 10 min). The `/g/` and `/u/` pages get their `og:image` and `twitter:card` from Go. *Not checked:* an actual Slack unfurl, which needs the deploy.

### Phase 8 · Hardening

- `cmd/swarm`: N bot clients over real WS and real SSH against a staging app on the production machine size, ramping to 5,000. Record p50/p99 move latency, memory and CPU, and publish them in the README with the exact command.
- Security review (`/security-review` + manual): rate limits on every endpoint, CSP (no inline script), cookie flags, OAuth state, WebSocket origin, SSH resource caps, SQL only through sqlc, terminal escape sanitization, admin command authorization, dependency audit (`govulncheck`, `pnpm audit`) in CI.
- Ops: graceful shutdown (drain, persist, tell clients "back in a moment"), rehydrate on boot, verified in staging by deploying during a live game. Sentry, Grafana Cloud scrape, uptime monitor (Better Stack free or similar) for both `https://` and a TCP check on port 22. Public `/status` page.
- Admin over SSH: `ssh battlesship.com admin` (admins only): ban, rename, resolve reports, live connections view.
- **Exit:** load numbers meet §2.12; a deploy during a live cross-client game loses nothing; the security checklist is all ticked.
- *As built (v0.0.9):* `cmd/swarm` runs locally against one server held to one core and 400 MiB (no paid staging app); the numbers and the exact command are in the README. **§2.12 is not met on the 512 MB machine:** a terminal costs ~1 MB (Bubble Tea's cell buffers), so 2,500 SSH players cannot fit; production caps terminals at 150 (`SSH_MAX_TOTAL`, refused at connect) and sets `GOMEMLIMIT=400MiB`. Measured: 1,500 browsers + 150 terminals (750 games, ~1,200 moves/s) at p50 2 ms, p99 80 ms. Fixes the load test found: terminals reuse their last frame on idle ticks; presence and results are broadcast only on change and batched every 2 s; terminal broadcasts are spread over 1.5 s (the simultaneous redraw was the p99); the Postgres pool is 20 (pgx's default is 4 on one CPU, with a transaction per move). Security: per-IP limits on `/api/`, `/ws`, `/og/`, `/auth/` (20/s, burst 100; writes and sign-in 1 per 2 s, burst 10; `Fly-Client-IP`), 10 messages/s per client in the hub (`rate_limited`), SSH session and connection caps, `pnpm audit` next to `govulncheck` in CI; CSP, cookie flags, OAuth state + PKCE, WebSocket origin, sqlc-only SQL and terminal sanitising were already in place and checked. `PER_IP_LIMITS=off` lifts the per-address limits for load and e2e tests. Ops: Sentry gets error-level log lines and HTTP/SSH handler panics when `SENTRY_DSN` is set (errors only, no tracing); `/status` (and `/api/v1/status`) shows version, uptime, database and players; on shutdown every client is told "restarting"; pprof is on the private metrics port. Admin: `ssh battlesship.com admin conns|reports|resolve N|ban NAME|unban NAME|rename NAME NEW` for accounts with `accounts.is_admin` (granted in SQL: `UPDATE accounts SET is_admin = true WHERE handle = '…'`); anyone else gets "unknown command". Signed-in captains file reports with `report NAME REASON`. A ban stops sign-in by key, GitHub and browser session and kicks live sessions; *shortcut:* the banned person can still play as a guest. Uptime is watched by Better Stack (HTTPS + TCP 22, set up by the owner); Fly's managed Prometheus scrapes `/metrics`, so no Grafana Cloud.

### Phase 9 · Launch kit

- README: hero GIFs (VHS tapes in `tapes/` regenerated in CI; web capture via Playwright video), a 30-second pitch, an architecture diagram, "Try it" (`ssh battlesship.com`), engineering highlights linking to code, benchmark tables, and how to run locally in one command (`docker compose up` with Postgres + `make dev`).
- docs: `architecture.md`, `protocol.md`, `rating.md` (with the worked example), `fairness.md`, `bots.md`, `simulation.md`, `ops.md`.
- SSHFP DNS record + fingerprint on the site; `security.txt`; privacy page.
- Launch posts drafted for Show HN, r/golang, r/commandline, X/LinkedIn (you post them).
- **Exit:** every line of §2 is checked off by `scripts/launch-check` (automatable lines) and a manual checklist (the rest).

---

## 8. What I need from you (only you can do these)

1. **Buy `battlesship.com`** and point its nameservers or records where I tell you in Phase 0 (A/AAAA to the Fly IPs, plus SSHFP later).
2. **Fly.io:** confirm you're logged in (`fly auth whoami`) with billing on; I'll create the app and allocate the dedicated IPv4 (about $2/mo; the machine is about $3/mo).
3. **Neon:** create a project `battlesship` in AWS eu-central-1 (Frankfurt) and give me the pooled + direct connection strings (as Fly secrets; never pasted in chat).
4. **GitHub:** create the public repo `battlesship` (or tell me to with `gh`), and an OAuth App with callback `https://battlesship.com/auth/github/callback` (plus a dev app for `http://localhost:8080`).
5. **Sentry** (free) project DSNs for Go and React; **Grafana Cloud** free stack (optional, Phase 8).
6. Approve the art direction once the mocks in `design/screens.md` exist (end of Phase 0). This is the one design checkpoint.
7. Post the launch posts yourself (Phase 9).

Nothing else blocks me: I can build Phases 1–4 entirely locally against Docker Postgres while you set up the accounts.
