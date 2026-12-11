# 0004 · The terminal UI is a protocol client, like the browser

**Status:** accepted · 2026-12-11

## Context

The Bubble Tea UI runs inside the server process, so it could call the game
code directly. The browser can't; it goes through the WebSocket protocol.
Two paths into the game means two sets of behaviour and two sets of bugs.

## Decision

The TUI talks to the hub only through the same `Client` interface the
WebSocket adapter implements, receiving the same `proto` messages (in memory,
without JSON encoding). Bots implement the same interface too.

## Consequences

- Behaviour cannot diverge between clients; a feature is implemented once in
  the hub and rendered twice.
- The cross-client e2e test (web vs. SSH in one match) exercises a single
  code path.
- Every match is also a match state machine that is a fold over events, which
  makes replays, reconnects, spectating and crash recovery the same code.
