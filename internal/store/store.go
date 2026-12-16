// Package store is the durable record: Postgres in production (pgx + sqlc,
// goose migrations embedded and run on boot) and an in-memory twin for
// tests and the simulator. Both rate games with the same function.
package store

import (
	"context"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/rating"
	"github.com/JavierPoduje/battlesship/internal/store/db"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Rate is the rating change for one finished game between two accounts.
// winner is 0 or 1.
func Rate(r [2]rating.Rating, winner int) [2]rating.Rating {
	score := [2]float64{}
	score[winner] = 1
	return [2]rating.Rating{
		rating.Update(r[0], []rating.Result{{Opp: r[1], Score: score[0]}}),
		rating.Update(r[1], []rating.Result{{Opp: r[0], Score: score[1]}}),
	}
}

// Delta is the change players see: the difference of the rounded ratings.
func Delta(before, after rating.Rating) int {
	return int(math.Round(after.R)) - int(math.Round(before.R))
}

// rated reports whether a finished match moves ratings.
func rated(s *match.State, e match.Event) bool {
	return e.End != nil && e.End.Rated && e.End.Winner >= 0 && isAccount(s.Config.Seats[0].Player) && isAccount(s.Config.Seats[1].Player)
}

// isAccount tells account ids from "guest:…" and "bot:…" players.
func isAccount(player string) bool { return !strings.Contains(player, ":") }

// Postgres is the production store.
type Postgres struct {
	pool *pgxpool.Pool
	q    *db.Queries

	lbMu sync.Mutex
	lb   map[game.Mode]proto.Leaderboard // nil after a finish: rebuilt on read
}

// Migrate applies pending migrations. Use the direct (unpooled) URL:
// migrations need session state PgBouncer does not keep.
func Migrate(ctx context.Context, url string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return err
	}
	sqlDB := stdlib.OpenDB(*cfg)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, mustSub(migrations, "migrations"))
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

// Open connects the pool (the pooled URL in production).
func Open(ctx context.Context, url string) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	// Every move is a transaction. pgx's default (one connection per CPU, at
	// least 4) queues moves on a 1-CPU machine; Neon's pooler takes many
	// more. A pool_max_conns in the URL still wins.
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = 20
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool, q: db.New(pool)}, nil
}

// Close closes the pool.
func (s *Postgres) Close() { s.pool.Close() }

// Ping checks the database answers, for the status page.
func (s *Postgres) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// CreateAccount makes an account (auth arrives in Phase 5; tests and the
// simulator need accounts now).
func (s *Postgres) CreateAccount(ctx context.Context, handle string) (string, error) {
	id, err := s.q.CreateAccount(ctx, handle)
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// AccountByKey finds the account an SSH key belongs to.
func (s *Postgres) AccountByKey(ctx context.Context, fingerprint string) (id, handle string, ok bool, err error) {
	row, err := s.q.AccountByKey(ctx, fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	_ = s.q.TouchKey(ctx, fingerprint)
	return row.ID.String(), row.Handle, true, nil
}

// Claim creates an account with this callsign and binds the SSH key to it.
func (s *Postgres) Claim(ctx context.Context, handle, fingerprint, publicKey string) (id string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		uid, err := q.CreateAccount(ctx, handle)
		if isUnique(err) {
			return auth.ErrCallsignTaken
		}
		if err != nil {
			return err
		}
		if err := q.InsertKey(ctx, db.InsertKeyParams{Fingerprint: fingerprint, AccountID: uid, PublicKey: publicKey}); err != nil {
			if isUnique(err) {
				return ErrKeyLinked
			}
			return err
		}
		id = uid.String()
		return nil
	})
	return id, err
}

// ErrKeyLinked means the SSH key already belongs to an account.
var ErrKeyLinked = errors.New("this key already belongs to a captain")

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// Append persists events in order; the Created event also creates the
// match row, and the placement that starts the battle stamps it.
func (s *Postgres) Append(ctx context.Context, st *match.State, evs []match.Event) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		for _, e := range evs {
			if err := s.append(ctx, q, st, e); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Postgres) append(ctx context.Context, q *db.Queries, st *match.State, e match.Event) error {
	id := st.Config.ID
	if e.Kind == match.Created {
		c := e.Config
		if err := q.InsertMatch(ctx, db.InsertMatchParams{
			ID: c.ID, Pool: c.Mode.String(), TimeControl: c.TC.ID, Rated: c.Rated, CreatedAt: ts(e.At),
			P1Account: account(c.Seats[0].Player), P2Account: account(c.Seats[1].Player),
			P1Label: c.Seats[0].Label, P2Label: c.Seats[1].Label, P1Client: c.Seats[0].Client, P2Client: c.Seats[1].Client,
		}); err != nil {
			return fmt.Errorf("insert match %s: %w", id, err)
		}
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := q.InsertEvent(ctx, db.InsertEventParams{MatchID: id, Seq: e.Seq, At: ts(e.At), Kind: string(e.Kind), Payload: payload}); err != nil {
		return fmt.Errorf("insert event %s/%d: %w", id, e.Seq, err)
	}
	if e.Kind == match.Placed && st.Phase != match.Placement {
		return q.MarkStarted(ctx, db.MarkStartedParams{ID: id, StartedAt: ts(e.At)})
	}
	return nil
}

// Finish records the Finished event, the match result and, for a rated
// game, both ratings and their history, all in one transaction. It returns
// the rating deltas (also written into the stored event).
func (s *Postgres) Finish(ctx context.Context, st *match.State, e match.Event) (stored match.End, err error) {
	c := st.Config
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		deltas := [2]int{}
		end := *e.End
		end.Rated = false
		var before [2]rating.Rating
		if rated(st, e) {
			// Lock in a fixed order so two finishing games never deadlock.
			// The locks also serialize the anti-farming count for a pair.
			order := [2]int{0, 1}
			if c.Seats[1].Player < c.Seats[0].Player {
				order = [2]int{1, 0}
			}
			for _, p := range order {
				row, err := q.LockRating(ctx, db.LockRatingParams{
					AccountID: account(c.Seats[p].Player), Pool: c.Mode.String(),
					Rating: rating.Default.R, Rd: rating.Default.RD, Vol: rating.Default.Vol,
				})
				if err != nil {
					return err
				}
				before[p] = rating.Rating{R: row.Rating, RD: row.Rd, Vol: row.Vol}
			}
			ok, err := s.eligible(ctx, q, c, e.At)
			if err != nil {
				return err
			}
			end.Rated = ok
		}
		if end.Rated {
			after := Rate(before, e.End.Winner)
			for p := range 2 {
				won := 0
				if p == e.End.Winner {
					won = 1
				}
				if err := q.SaveRating(ctx, db.SaveRatingParams{
					AccountID: account(c.Seats[p].Player), Pool: c.Mode.String(), Rating: after[p].R, Rd: after[p].RD,
					Vol: after[p].Vol, UpdatedAt: ts(e.At), Won: int32(won), Lost: int32(1 - won),
				}); err != nil {
					return err
				}
				if err := q.InsertRatingHistory(ctx, db.InsertRatingHistoryParams{
					AccountID: account(c.Seats[p].Player), Pool: c.Mode.String(), MatchID: c.ID,
					Rating: after[p].R, Rd: after[p].RD, At: ts(e.At),
				}); err != nil {
					return err
				}
				deltas[p] = Delta(before[p], after[p])
			}
		}
		end.Deltas = deltas
		e.End = &end
		stored = end
		if err := s.append(ctx, q, st, e); err != nil {
			return err
		}
		commits := commitHex(st)
		winner := pgtype.Int2{}
		if end.Winner >= 0 {
			winner = pgtype.Int2{Int16: int16(end.Winner + 1), Valid: true}
		}
		return q.FinishMatch(ctx, db.FinishMatchParams{
			ID: c.ID, EndedAt: ts(e.At), Winner: winner, EndReason: text(end.Reason),
			P1Commit: text(commits[0]), P2Commit: text(commits[1]),
			P1RatingDelta: pgtype.Int4{Int32: int32(deltas[0]), Valid: true},
			P2RatingDelta: pgtype.Int4{Int32: int32(deltas[1]), Valid: true},
			Rated:         end.Rated,
		})
	})
	if err == nil {
		s.dropLeaderboards()
	}
	return stored, err
}

// Rating is a player's current rating in a pool (Default if unrated).
func (s *Postgres) Rating(ctx context.Context, player string, pool game.Mode) (rating.Rating, error) {
	if !isAccount(player) {
		return rating.Default, nil
	}
	row, err := s.q.GetRating(ctx, db.GetRatingParams{AccountID: account(player), Pool: pool.String()})
	if errors.Is(err, pgx.ErrNoRows) {
		return rating.Default, nil
	}
	return rating.Rating{R: row.Rating, RD: row.Rd, Vol: row.Vol}, err
}

// Live lists matches that have not finished, oldest first.
func (s *Postgres) Live(ctx context.Context) ([]string, error) { return s.q.LiveMatches(ctx) }

// Events loads a match's log.
func (s *Postgres) Events(ctx context.Context, id string) ([]match.Event, error) {
	rows, err := s.q.MatchEvents(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]match.Event, len(rows))
	for i, raw := range rows {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, fmt.Errorf("match %s event %d: %w", id, i+1, err)
		}
	}
	return out, nil
}

// History is every rating_history row in the order it was written.
func (s *Postgres) History(ctx context.Context) ([]db.RatingHistory, error) {
	return s.q.RatingHistory(ctx)
}

func commitHex(st *match.State) [2]string {
	var out [2]string
	for p := range 2 {
		if st.Placed[p] {
			h := game.Commit(st.Layouts[p], st.Salts[p])
			out[p] = hex.EncodeToString(h[:])
		}
	}
	return out
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func account(player string) pgtype.UUID {
	var u pgtype.UUID
	if isAccount(player) {
		_ = u.Scan(player) // invalid ids stay NULL
	}
	return u
}
