# 0001 · One binary serves SSH, HTTP and the web client

**Status:** accepted · 2026-12-11

## Context

A terminal player (SSH) and a browser player (WebSocket) must meet in the same
match, see the same presence counters and get the same rating updates in real
time. The usual shape is separate SSH and web services joined by a message bus
(Redis pub/sub, NATS).

## Decision

One Go process listens on :2222 (SSH, via Wish) and :8080 (HTTP + WebSocket)
and embeds the built React client with `go:embed`. Matches, the lobby and
presence live in that process's memory. Both transports plug into the same hub
through one `Client` interface.

## Consequences

- A terminal player and a browser player are two goroutines in one address
  space; a move reaches the opponent without serialization or a broker hop.
- One artifact to build, version, deploy and roll back.
- Horizontal scaling needs work. One `shared-cpu-1x` machine is expected to
  hold several thousand concurrent connections (to be measured in Phase 8).
  The scale-out path, if it is ever needed: shard matches by ID across
  machines, route SSH by consistent hashing at a TCP proxy, and broadcast
  presence over NATS. Matches never span machines, so the hub stays local.
- Deploys restart the process, so match state must survive restarts. That is
  handled by the event log (see 0004 and Phase 2's rehydration).
