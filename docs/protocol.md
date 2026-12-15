# Protocol

Clients (terminal, browser, bots) and the server exchange JSON envelopes over
one connection. The Go types in [`internal/proto`](../internal/proto/proto.go)
are the source of truth; `make gen` writes the TypeScript twin to
`web/src/proto/proto.gen.ts`, and CI fails if it is stale.

```json
{ "v": 1, "t": "match.event", "seq": 41, "d": { "kind": "volley", "...": "..." } }
```

- `v` is the protocol version. A server rejects any other.
- `t` names the message. Unknown types and unknown fields are rejected.
- `seq` is set on match events only: it is the event's sequence number in
  the match's log, so a reconnecting client sends `resume {match, lastSeq}`
  and gets exactly what it missed (or a fresh `match.snapshot` if the gap is
  over 200 events).

## Server → client

| t | when |
| --- | --- |
| `hello` | first message: who you are, server time, protocol version |
| `pong` | answer to `ping`, for clock-offset estimation |
| `presence` | online counters (terminal/web split), at most every 2 s; bots never count |
| `queue.status` | while searching: time waited, current rating window |
| `room.status` | your private room's code |
| `match.snapshot` | the whole match as you may see it (on attach, or a big resume gap) |
| `match.event` | one change: `placed`, `battle_started`, `volley`, `suspended`, `resumed`, `controller`, `presence`, `finished` |
| `error` | a rejected request: stable `code`, human `message`, `ref` = the `t` it answers |

## Client → server

`queue.join {mode, tc, ranked}`, `queue.leave`, `room.create {mode, tc}`,
`room.join {code}`, `place.submit {layout}` (empty layout: auto-place),
`fire {cells}`, `resign`, `spectate {match}`, `resume {match, lastSeq}`,
`ping {clientNow}`.

## What a client may see

Redaction happens in one place, `internal/match/view.go`, when each event is
applied. A player's own clients get their fleet; nobody gets the
opponent's until the end. Ships are revealed as they sink; at the end,
`finished` carries both fleets and salts so each side checks the commitment
it received in `battle_started` (`SHA-256(layout encoding ‖ salt)`, see
[ADR 0003](adr/0003-fleet-commitments.md)). The simulator checks every
message to every viewer against this rule.

## Clocks

Every `battle_started`, `volley`, `suspended`, `resumed` and `finished`
carries `clock {left: [ms, ms], running, serverNow}`. Clients count down
locally from `serverNow` corrected by their `ping` offset; only the server
decides a flag. During a server restart clocks are frozen (`suspended` …
`resumed`), and after a crash the time since the last event is credited.
