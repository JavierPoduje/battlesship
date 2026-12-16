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
    p1_commit = $5, p2_commit = $6, p1_rating_delta = $7, p2_rating_delta = $8, rated = $9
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

-- name: GetAccount :one
SELECT id, handle, github_id, created_at FROM accounts WHERE id = $1 AND deleted_at IS NULL;

-- name: AccountByGitHub :one
SELECT id, handle FROM accounts WHERE github_id = $1 AND deleted_at IS NULL AND banned_at IS NULL;

-- name: CreateGitHubAccount :one
INSERT INTO accounts (handle, github_id) VALUES ($1, $2) RETURNING id;

-- name: SetGitHub :exec
UPDATE accounts SET github_id = $2 WHERE id = $1;

-- name: Rename :exec
UPDATE accounts SET handle = $2 WHERE id = $1;

-- name: InsertKeyComment :exec
INSERT INTO ssh_keys (fingerprint, account_id, public_key, comment) VALUES ($1, $2, $3, $4);

-- name: KeyOwner :one
SELECT account_id FROM ssh_keys WHERE fingerprint = $1;

-- name: Keys :many
SELECT fingerprint, public_key, comment, created_at, last_used_at FROM ssh_keys WHERE account_id = $1 ORDER BY created_at;

-- name: DeleteKey :execrows
DELETE FROM ssh_keys WHERE account_id = $1 AND fingerprint = $2;

-- name: InsertSession :exec
INSERT INTO web_sessions (id_hash, account_id, expires_at, user_agent) VALUES ($1, $2, $3, $4);

-- name: SessionAccount :one
UPDATE web_sessions s SET last_seen_at = now()
FROM accounts a
WHERE s.id_hash = $1 AND s.expires_at > now() AND a.id = s.account_id AND a.deleted_at IS NULL AND a.banned_at IS NULL
RETURNING a.id, a.handle;

-- name: Sessions :many
SELECT id_hash, created_at, last_seen_at, user_agent FROM web_sessions
WHERE account_id = $1 AND expires_at > now() ORDER BY last_seen_at DESC;

-- name: DeleteSession :execrows
DELETE FROM web_sessions WHERE account_id = $1 AND id_hash = $2;

-- name: DeleteSessions :exec
DELETE FROM web_sessions WHERE account_id = $1;

-- name: InsertLinkCode :exec
INSERT INTO link_codes (code, direction, account_id, web_session_hash, expires_at) VALUES ($1, $2, $3, $4, $5);

-- name: PeekLinkCode :one
SELECT l.account_id, a.handle FROM link_codes l LEFT JOIN accounts a ON a.id = l.account_id
WHERE l.code = $1 AND l.direction = $2 AND l.consumed_at IS NULL AND l.expires_at > now();

-- name: ConsumeLinkCode :one
UPDATE link_codes SET consumed_at = now()
WHERE code = $1 AND direction = $2 AND consumed_at IS NULL AND expires_at > now()
RETURNING account_id, web_session_hash;

-- name: AccountMatches :many
SELECT id, pool, time_control, rated, created_at, ended_at, p1_account, p2_account, p1_label, p2_label,
       winner, end_reason, p1_rating_delta, p2_rating_delta
FROM matches WHERE p1_account = $1 OR p2_account = $1 ORDER BY created_at;

-- name: AccountRatings :many
SELECT pool, rating, rd, games, wins, losses FROM ratings WHERE account_id = $1 ORDER BY pool;

-- name: LiveMatchesOf :one
SELECT count(*) FROM matches WHERE status = 'live' AND (p1_account = $1 OR p2_account = $1);

-- name: AnonymizeP1 :exec
UPDATE matches SET p1_label = 'deleted captain' WHERE p1_account = $1;

-- name: AnonymizeP2 :exec
UPDATE matches SET p2_label = 'deleted captain' WHERE p2_account = $1;

-- name: CreatedEvents :many
SELECT e.match_id, e.seq, e.payload FROM match_events e JOIN matches m ON m.id = e.match_id
WHERE (m.p1_account = $1 OR m.p2_account = $1) AND e.kind = 'created';

-- name: SetEventPayload :exec
UPDATE match_events SET payload = $3 WHERE match_id = $1 AND seq = $2;

-- name: DeleteAccount :exec
DELETE FROM accounts WHERE id = $1;

-- name: PairGames :one
-- Rated games two accounts finished against each other since a time.
SELECT count(*) FROM matches
WHERE rated AND status = 'finished' AND ended_at > sqlc.arg(since)
  AND ((p1_account = sqlc.arg(a) AND p2_account = sqlc.arg(b)) OR (p1_account = sqlc.arg(b) AND p2_account = sqlc.arg(a)));

-- name: Standings :many
SELECT r.account_id, a.handle::text AS handle, r.rating, r.rd, r.vol, r.games, r.wins, r.losses
FROM ratings r JOIN accounts a ON a.id = r.account_id
WHERE r.pool = $1 AND r.rd < 110 AND r.games >= sqlc.arg(min_games)::int AND a.banned_at IS NULL AND a.deleted_at IS NULL;

-- name: AccountByHandle :one
SELECT id, handle::text AS handle, github_id, created_at FROM accounts WHERE handle = $1 AND deleted_at IS NULL;

-- name: AccountHistory :many
SELECT pool, rating, at FROM rating_history WHERE account_id = $1 ORDER BY at, match_id;

-- name: RecentFinished :many
SELECT id FROM matches
WHERE status = 'finished' AND (p1_account = $1 OR p2_account = $1)
ORDER BY ended_at DESC LIMIT $2;

-- name: EventsOf :many
SELECT match_id, payload FROM match_events WHERE match_id = ANY(sqlc.arg(ids)::text[]) ORDER BY match_id, seq;

-- name: IsAdmin :one
SELECT is_admin FROM accounts WHERE id = $1 AND deleted_at IS NULL AND banned_at IS NULL;

-- name: MakeAdmin :execrows
UPDATE accounts SET is_admin = true WHERE handle = $1 AND deleted_at IS NULL;

-- name: SetBanned :one
UPDATE accounts SET banned_at = CASE WHEN sqlc.arg(banned)::bool THEN now() END
WHERE handle = $1 AND deleted_at IS NULL
RETURNING id;

-- name: InsertReport :exec
INSERT INTO reports (reporter, target_account, reason) VALUES ($1, $2, $3);

-- name: OpenReports :many
SELECT r.id, coalesce(rp.handle::text, '')::text AS reporter, t.handle::text AS target, r.reason, r.created_at
FROM reports r JOIN accounts t ON t.id = r.target_account LEFT JOIN accounts rp ON rp.id = r.reporter
WHERE r.resolved_at IS NULL ORDER BY r.created_at;

-- name: ResolveReport :execrows
UPDATE reports SET resolved_at = now() WHERE id = $1 AND resolved_at IS NULL;
