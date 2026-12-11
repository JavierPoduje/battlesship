# 0005 · JSON over WebSocket, with TypeScript types generated from Go

**Status:** accepted · 2026-12-11

## Context

Battleship is turn-based: a busy match exchanges a few messages per second.
Binary formats (protobuf, MessagePack) save bytes that don't matter here and
make the traffic harder to inspect.

## Decision

Messages are JSON envelopes `{v, t, seq, d}` over WebSocket
(`github.com/coder/websocket`). Go structs in `internal/proto` are the single
source of truth; `cmd/gen` emits `web/src/proto/gen.ts` with a discriminated
union per direction and type guards. CI fails if the generated file is stale.
Design tokens and copy follow the same pattern (`design/*.json` → Go + TS +
CSS), already in place.

## Consequences

- Readable in devtools; trivial to script against for the load swarm.
- Zero drift between server and client types.
- Protocol versioning via `v`; a client with an older major version is told to
  reload.
