<h1 align="center">◈ battlesship</h1>

<p align="center"><b>Naval warfare for terminals and browsers.</b><br>
A ranked, real-time naval battle game you play from <code>ssh battlesship.com</code> or from a browser:<br>
same match, same ratings, either side on either client.</p>

---

> **Status: Phase 8 of 9, playable in the terminal and the browser.** Play a
> bot or a friend from either side, ranked or not. Your SSH key is your login;
> it signs browsers in too (`ssh battlesship.com login CODE`, or `w` in the
> menu for a QR code). Leaderboards, profiles with shot and placement
> heatmaps, and replays of every finished game work on both clients. You can
> watch live games (the home page always shows Kraken vs Sonar with Kraken's
> odds shaded in), follow the results ticker, and send quick emotes (`1`–`5`).
> Replay and profile links unfurl into board images. [/status](https://battlesship.com/status)
> shows what is running. The full plan is in [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md).

The test that proves the idea is
[`web/e2e/play.spec.ts` › cross-client](web/e2e/play.spec.ts): a browser opens a
private room, a real SSH client (`cmd/sshplay`) joins it with
`ssh … join CODE`, and the two play one game to the end, each seeing the
other's result.

```
ssh battlesship.com              # play: quick match, ranked, a bot, a private room
ssh battlesship.com join XK4P    # join a friend's room
ssh battlesship.com ascii        # plain ASCII glyphs
ssh battlesship.com login K7Q-2MX  # sign in the browser showing that code
ssh battlesship.com top --json | jq  # the leaderboard (classic or salvo)
ssh battlesship.com stats kestrel    # a captain's record
ssh battlesship.com replay ID        # step through a finished game
ssh battlesship.com report NAME why  # report a captain to the admins
```

<p align="center"><img src="docs/img/web-splash.png" alt="The battlesship web client: a sonar ping rippling across an empty 10×10 sea" width="720"></p>

## The idea

Two people start a game: one in iTerm, one in Chrome. They don't need to know
or care. The terminal and the browser are two renderings of the same product,
built from one design source and one protocol.

- **One Go binary** serves SSH ([Wish](https://github.com/charmbracelet/wish) +
  [Bubble Tea](https://github.com/charmbracelet/bubbletea)), HTTP, WebSocket and
  the embedded React client. Terminal and browser players meet in the same
  memory. ([ADR 0001](docs/adr/0001-single-binary.md))
- **One design source.** [`design/tokens.json`](design/tokens.json) and
  [`design/copy.json`](design/copy.json) generate Go for the terminal and
  TypeScript + CSS for the web. Every color, glyph and sentence exists once.
  Glyphs wider than one terminal cell are rejected by the generator, and a web
  test checks every glyph exists in the subsetted font.
- **Bit-identical animation.** The sonar ping is one pure function in Go and
  one in TypeScript, both held to a shared fixture
  ([`design/fixtures/sonar.json`](design/fixtures/sonar.json)). That test
  caught a one-ulp floating-point mismatch on the first run (see the note in
  [`internal/tui/sonar.go`](internal/tui/sonar.go)).
- **Planned:** Glicko-2 ratings, provably fair fleets (SHA-256 commitments
  checked by both clients), chess clocks, three bots including one that models
  your ship placement habits, live spectating, replays and a deterministic
  simulation suite. See the plan.

All screens are mocked at 80×24 in [`design/screens.md`](design/screens.md).

## Run it locally

Requirements: Go (the toolchain in `go.mod` downloads itself), Node 24, pnpm,
and `sqlc` for `make gen`. Without `DATABASE_URL` the server keeps matches in
memory; `make db` starts a local Postgres (set
`DATABASE_URL=postgres://postgres:pg@localhost:55432/battlesship?sslmode=disable`).

```sh
make setup        # web dependencies + Playwright's Chromium
make build        # web client → embedded → bin/battlesship
./bin/battlesship # HTTP on :8080, SSH on :2222
make ssh          # in another terminal
```

`make dev` runs the Go server with live reload alongside Vite on :5173.
`make check` runs everything CI runs. `make help` lists the rest.

## Layout

```
cmd/battlesship   the server: SSH + HTTP + embedded web client
cmd/gen           design/*.json and internal/proto → Go, TypeScript, CSS
cmd/botbench      measures the bots → docs/bots.md
cmd/simulate      100k chaos matches, invariants checked after every step
design/           tokens, copy, screen mocks, cross-language fixtures
internal/game     rules: board, fleet, shots, Classic/Salvo, commitments
internal/rating   Glicko-2
internal/clock    real/fake clocks, the chess clock
internal/bot      Dinghy, Sonar, Kraken, and the bot client
internal/proto    every client↔server message (source of the TS types)
internal/match    one match: event fold, rules engine, redaction, actor
internal/hub      sessions, matchmaking, rooms, spectators, restore
internal/store    Postgres (pgx + sqlc + goose) and an in-memory twin
internal/design   generated tokens for Go
internal/sshserver Wish server: limits, logging, commands, TUI routing
internal/server   HTTP: SPA serving, security headers, health
internal/tui      Bubble Tea screens
web/              React 19 + Vite + TanStack Router client
docs/adr/         architecture decision records
```

## Tests

- Go: unit tests, TUI golden snapshots at 80×24 / 120×36 in Unicode and ASCII
  (`make golden` to update), a full Bubble Tea program loop via teatest, and
  race detection.
- Web: Vitest (sonar parity, font coverage) and Playwright against the real
  binary on desktop and mobile.
- Simulation: `make sim` plays 100,000 matches through the real engine and
  store with disconnects, duplicate commands, stale resumes and server
  crashes, and checks after every step that no message leaks a hidden ship,
  that replaying the stored events reproduces the state, and that ratings
  equal a recomputation from history. CI runs a fixed seed and a random one.
- CI: generated-file freshness, golangci-lint, govulncheck, Biome, `tsc`, the
  Docker image build. Web dependencies must be at least 24 hours old
  (`web/pnpm-workspace.yaml`).

## Load test

`cmd/swarm` connects real clients to a running server: browsers over
WebSocket that queue, get paired and play whole games with Sonar's logic (a
move every 0.3–0.9 s), and terminals over SSH sitting in the menu. Latency is
measured at the client, from sending a shot to receiving its result, so it
includes the Postgres commit every move makes.

```
PER_IP_LIMITS=off GOMAXPROCS=1 GOMEMLIMIT=400MiB SSH_MAX_TOTAL=300 \
  DATABASE_URL=postgres://… go run ./cmd/battlesship &
go run ./cmd/swarm -ws 1500 -ssh-n 150 -ramp 30s -hold 90s -pid $!
```

Measured on 2026-12-16 with the server held to one core and the
production memory limit (an Apple M-series core, local Postgres 17; a
Fly shared CPU is slower, and Neon is a network hop away):

| Load | Games at once | Moves | p50 | p99 | Server |
|---|---|---|---|---|---|
| 2,500 browsers | 1,250 | ~2,000/s | 2 ms | 272 ms (most 5-s windows 40–140 ms) | 35–48% of a core, ~400 MB |
| 1,500 browsers + 150 terminals | 750 | ~1,200/s | 2 ms | 80 ms | 27–41% of a core, ~405 MB |
| 2,000 browsers + 300 terminals | 1,000 | ~1,600/s | 5 ms | 910 ms | ~90% of a core, ~590 MB: over the machine |

**The plan's target, 5,000 clients with half on SSH on the 512 MB machine,
is not met.** Browsers are cheap (about 0.15 MB of the process each, most of it the live
game); a terminal costs about 1 MB, nearly all of it Bubble Tea's screen
buffers (`ultraviolet.NewBuffer`, a full grid of styled cells per frame).
2,500 terminals would need about 2.5 GB. Production therefore caps terminals
at 150 (`SSH_MAX_TOTAL`): the next one is refused at connect instead of
running the machine out of memory and ending every game on it. Raising the
cap means a bigger machine.

What the load test changed: terminals in the menu no longer redraw on every
clock tick, presence and results are sent only when they change and in one
batch every two seconds, terminals get those batches spread over 1.5 s
instead of all redrawing at once (that burst was the p99), and the database
pool is 20 connections instead of one per CPU (4 on a one-CPU machine, with
a transaction per move).

## License

MIT. Fonts: JetBrains Mono and Departure Mono, both SIL Open Font License
(see `web/fonts-src/`). Not affiliated with Hasbro.
