# 0002 · Glicko-2 ratings, written in-house

**Status:** accepted · 2026-12-11

## Context

Players expect a chess-style rating ("ELO"). Plain Elo has no notion of
uncertainty: a new account with a fixed K-factor either swings wildly or
converges slowly, and a returning player's rating is treated as fresh as an
active one's.

## Decision

Use Glicko-2 (Glickman, 2012), updated after every game (each game is its own
rating period, as on Lichess). Start at 1500, RD 350, volatility 0.06,
τ = 0.5. A rating is shown as provisional (`1544?`) while RD > 110, and only
non-provisional players with 10+ games appear on leaderboards. Classic and
Salvo are separate pools.

The algorithm is about 200 lines, written in `internal/rating` rather than
imported: the Go libraries found are unmaintained and disagree on parameters,
and the implementation is easy to verify against the worked example in
Glickman's paper (1500/200 → 1464.06/151.52, σ' = 0.05999).

## Consequences

- New players converge within ~10 games; inactive players' RD grows.
- `docs/rating.md` explains the math with the worked example.
- Games against bots are never rated.
