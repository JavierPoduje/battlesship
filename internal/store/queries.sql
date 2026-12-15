-- name: CreateAccount :one
INSERT INTO accounts (handle) VALUES ($1) RETURNING id;

-- name: InsertMatch :exec
INSERT INTO matches (id, pool, time_control, rated, status, created_at,
                     p1_account, p2_account, p1_label, p2_label, p1_client, p2_client)
VALUES ($1, $2, $3, $4, 'live', $5, $6, $7, $8, $9, $10, $11);

-- name: MarkStarted :exec
UPDATE matches SET started_at = $2 WHERE id = $1 AND started_at IS NULL;

-- name: InsertEvent :exec
INSERT INTO match_events (match_id, seq, at, kind, payload) VALUES ($1, $2, $3, $4, $5);

-- name: MatchEvents :many
SELECT payload FROM match_events WHERE match_id = $1 ORDER BY seq;

-- name: LiveMatches :many
SELECT id FROM matches WHERE status = 'live' ORDER BY created_at;

-- name: FinishMatch :exec
UPDATE matches
SET status = 'finished', ended_at = $2, winner = $3, end_reason = $4,
    p1_commit = $5, p2_commit = $6, p1_rating_delta = $7, p2_rating_delta = $8
WHERE id = $1;

-- name: GetRating :one
SELECT rating, rd, vol FROM ratings WHERE account_id = $1 AND pool = $2;

-- name: LockRating :one
-- Creates the row at the default rating if missing, then locks it.
INSERT INTO ratings (account_id, pool, rating, rd, vol)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (account_id, pool) DO UPDATE SET account_id = EXCLUDED.account_id
RETURNING rating, rd, vol;

-- name: SaveRating :exec
UPDATE ratings
SET rating = $3, rd = $4, vol = $5, games = games + 1,
    wins = wins + sqlc.arg(won)::int, losses = losses + sqlc.arg(lost)::int, updated_at = $6
WHERE account_id = $1 AND pool = $2;

-- name: InsertRatingHistory :exec
INSERT INTO rating_history (account_id, pool, match_id, rating, rd, at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: RatingHistory :many
SELECT account_id, pool, match_id, rating, rd, at FROM rating_history ORDER BY at, match_id, account_id;

-- name: AccountByKey :one
SELECT a.id, a.handle FROM ssh_keys k JOIN accounts a ON a.id = k.account_id
WHERE k.fingerprint = $1 AND a.deleted_at IS NULL AND a.banned_at IS NULL;

-- name: InsertKey :exec
INSERT INTO ssh_keys (fingerprint, account_id, public_key) VALUES ($1, $2, $3);

-- name: TouchKey :exec
UPDATE ssh_keys SET last_used_at = now() WHERE fingerprint = $1;
