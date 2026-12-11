# 0003 · Server-authoritative play with fleet commitments

**Status:** accepted · 2026-12-11

## Context

In a hidden-information game the client must never learn hidden ships, or a
player can read them off the WebSocket. But a fully trusted server could, in
principle, move ships mid-game.

## Decision

The server is authoritative: clients send intents (`fire G3`) and receive
results. Hidden ship coordinates never leave the match actor except through
`viewFor(viewer)`, the single redaction point.

At battle start the server sends each player `SHA-256(canonical(layout) ‖
salt)` for the opponent's fleet, with a fresh 32-byte salt per fleet. At game
end it reveals layout and salt; both clients recompute the hash (WebCrypto in
the browser, `crypto/sha256` in the terminal) and show `✓ fleet verified`.

## Consequences

- Cheating by inspecting traffic is impossible; the simulation suite asserts
  that no outgoing message ever contains an unrevealed ship cell.
- The server is bound to the layout it committed to before the first shot.
- The canonical layout encoding is part of the protocol and is versioned.
