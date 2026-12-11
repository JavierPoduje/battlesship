# 0006 · Neon Postgres with pgx, sqlc and goose

**Status:** accepted · 2026-12-11

## Context

The game needs durable accounts, ratings, match history and an append-only
event log per match. Live state is in memory (0001), so the database sees
moderate, mostly-append traffic.

## Decision

Neon Postgres in AWS eu-central-1 (Frankfurt), next to the Fly machine in
`fra`. Access through `pgx/v5` with queries written in SQL and compiled to Go
by `sqlc`; migrations by `goose`, embedded in the binary and run on boot.
Match finalization (status, ratings, history) is one transaction.

Rejected: Fly Managed Postgres (≈ $38/month floor for a portfolio project);
SQLite on a Fly volume (fine technically, but it pins the app to one volume
and makes backups our problem).

## Consequences

- Free tier is enough at launch; Neon branches give disposable databases for
  previews.
- Neon scales to zero after idle; the pool keeps one connection warm with a
  periodic heartbeat so the first visitor after a quiet period does not wait.
- Local development and CI use Postgres in Docker; nothing Neon-specific is
  used in queries.
