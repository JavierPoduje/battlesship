package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/rating"
	"github.com/JavierPoduje/battlesship/internal/store/db"
)

// Anti-farming (plan §3): a game is rated only between two accounts at
// least a day old, and at most PairLimit times per pair in any 24 hours.
const (
	MinAccountAge  = 24 * time.Hour
	PairLimit      = 3
	LeaderMinGames = 10
	leaderSize     = 100
	recentGames    = 20
)

// eligible is the anti-farming rule for a game finishing at `at`.
func eligible(created [2]time.Time, pairGames int, at time.Time) bool {
	return !created[0].After(at.Add(-MinAccountAge)) && !created[1].After(at.Add(-MinAccountAge)) && pairGames < PairLimit
}

// standing is one account's rating row in a pool.
type standing struct {
	id, handle          string
	r                   rating.Rating
	games, wins, losses int
}

// leaderboard ranks the established players of a pool.
func leaderboard(pool game.Mode, all []standing) proto.Leaderboard {
	var rows []standing
	for _, s := range all {
		if !s.r.Provisional() && s.games >= LeaderMinGames {
			rows = append(rows, s)
		}
	}
	slices.SortFunc(rows, func(a, b standing) int {
		return cmp.Or(cmp.Compare(b.r.R, a.r.R), cmp.Compare(b.games, a.games), cmp.Compare(a.handle, b.handle))
	})
	lb := proto.Leaderboard{Pool: pool.String(), Rows: []proto.LeaderRow{}}
	for i, s := range rows[:min(len(rows), leaderSize)] {
		lb.Rows = append(lb.Rows, proto.LeaderRow{
			Rank: i + 1, Handle: s.handle, Rating: int(math.Round(s.r.R)), RD: int(math.Round(s.r.RD)),
			Games: s.games, Wins: s.wins, Losses: s.losses,
		})
	}
	return lb
}

// profile builds a player's page from their standings, rating history
// and latest finished games (newest first, at most proto.ProfileGames).
func profile(a Account, pools []proto.PoolStats, games []*match.State) proto.Profile {
	p := proto.Profile{
		Handle: a.Handle, Since: a.Created.UnixMilli(), Pools: pools,
		FirstShots: make([]int, game.Cells), Placement: make([]int, game.Cells), Recent: []proto.GameLine{},
	}
	if p.Pools == nil {
		p.Pools = []proto.PoolStats{}
	}
	var shots, hits, wins, winShots int
	for _, s := range games {
		me := 0
		if s.Config.Seats[1].Player == a.ID {
			me = 1
		}
		mine := s.Shots[me]
		if len(p.Recent) < recentGames {
			line := proto.GameLine{
				ID: s.Config.ID, Pool: s.Config.Mode.String(), Rated: s.End.Rated, Opponent: s.Config.Seats[1-me].Label,
				Result: "none", Reason: s.End.Reason, Delta: s.End.Deltas[me], Shots: len(mine), At: s.LastAt.UnixMilli(),
			}
			switch s.End.Winner {
			case me:
				line.Result = "win"
			case 1 - me:
				line.Result = "loss"
			}
			p.Recent = append(p.Recent, line)
		}
		if s.End.Reason == "abort" {
			continue // nobody played: no statistics
		}
		p.Games++
		for _, sh := range mine {
			shots++
			if sh.Result != game.Miss {
				hits++
			}
		}
		if len(mine) > 0 {
			p.FirstShots[mine[0].Cell]++
		}
		if s.Placed[me] {
			for _, ship := range s.Layouts[me] {
				cells, _ := ship.Cells()
				for _, c := range cells {
					p.Placement[c]++
				}
			}
		}
		if s.End.Winner == me && s.End.Reason == "sunk" {
			wins++
			winShots += len(mine)
		}
	}
	if shots > 0 {
		p.Accuracy = int(math.Round(100 * float64(hits) / float64(shots)))
	}
	if wins > 0 {
		p.ShotsToWin = math.Round(10*float64(winShots)/float64(wins)) / 10
	}
	return p
}

// poolStats is one pool's standing for a profile.
func poolStats(pool game.Mode, s standing, rank int, history []proto.RatingPoint) proto.PoolStats {
	if history == nil {
		history = []proto.RatingPoint{}
	}
	return proto.PoolStats{
		Pool: pool.String(), Rating: int(math.Round(s.r.R)), RD: int(math.Round(s.r.RD)), Provisional: s.r.Provisional(),
		Rank: rank, Games: s.games, Wins: s.wins, Losses: s.losses, History: history,
	}
}

// rankOf is a handle's place on a leaderboard, or 0.
func rankOf(lb proto.Leaderboard, handle string) int {
	for _, r := range lb.Rows {
		if r.Handle == handle {
			return r.Rank
		}
	}
	return 0
}

// ---- Postgres ----

// eligible applies the anti-farming rule inside Finish's transaction.
func (s *Postgres) eligible(ctx context.Context, q *db.Queries, c match.Config, at time.Time) (bool, error) {
	var created [2]time.Time
	for p := range 2 {
		a, err := q.GetAccount(ctx, account(c.Seats[p].Player))
		if err != nil {
			return false, err
		}
		created[p] = a.CreatedAt.Time
	}
	n, err := q.PairGames(ctx, db.PairGamesParams{
		Since: ts(at.Add(-24 * time.Hour)), A: account(c.Seats[0].Player), B: account(c.Seats[1].Player),
	})
	if err != nil {
		return false, err
	}
	return eligible(created, int(n), at), nil
}

func (s *Postgres) dropLeaderboards() {
	s.lbMu.Lock()
	s.lb = nil
	s.lbMu.Unlock()
}

// Leaderboard is a pool's top players, from memory between finishes.
func (s *Postgres) Leaderboard(ctx context.Context, pool game.Mode) (proto.Leaderboard, error) {
	s.lbMu.Lock()
	defer s.lbMu.Unlock()
	if lb, ok := s.lb[pool]; ok {
		return lb, nil
	}
	rows, err := s.q.Standings(ctx, db.StandingsParams{Pool: pool.String(), MinGames: LeaderMinGames})
	if err != nil {
		return proto.Leaderboard{}, err
	}
	all := make([]standing, len(rows))
	for i, r := range rows {
		all[i] = standing{
			id: r.AccountID.String(), handle: r.Handle, r: rating.Rating{R: r.Rating, RD: r.Rd, Vol: r.Vol},
			games: int(r.Games), wins: int(r.Wins), losses: int(r.Losses),
		}
	}
	lb := leaderboard(pool, all)
	if s.lb == nil {
		s.lb = map[game.Mode]proto.Leaderboard{}
	}
	s.lb[pool] = lb
	return lb, nil
}

// Profile is a player's public page, by callsign.
func (s *Postgres) Profile(ctx context.Context, handle string) (proto.Profile, error) {
	r, err := s.q.AccountByHandle(ctx, handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return proto.Profile{}, ErrNotFound
	}
	if err != nil {
		return proto.Profile{}, err
	}
	a := Account{ID: r.ID.String(), Handle: r.Handle, Created: r.CreatedAt.Time}
	ratings, err := s.q.AccountRatings(ctx, r.ID)
	if err != nil {
		return proto.Profile{}, err
	}
	hist, err := s.q.AccountHistory(ctx, r.ID)
	if err != nil {
		return proto.Profile{}, err
	}
	var pools []proto.PoolStats
	for _, row := range ratings {
		if row.Games == 0 {
			continue
		}
		pool, _ := game.ParseMode(row.Pool)
		var h []proto.RatingPoint
		for _, x := range hist {
			if x.Pool == row.Pool {
				h = append(h, proto.RatingPoint{At: x.At.Time.UnixMilli(), Rating: int(math.Round(x.Rating))})
			}
		}
		lb, err := s.Leaderboard(ctx, pool)
		if err != nil {
			return proto.Profile{}, err
		}
		st := standing{r: rating.Rating{R: row.Rating, RD: row.Rd}, games: int(row.Games), wins: int(row.Wins), losses: int(row.Losses)}
		pools = append(pools, poolStats(pool, st, rankOf(lb, a.Handle), h))
	}
	ids, err := s.q.RecentFinished(ctx, db.RecentFinishedParams{P1Account: r.ID, Limit: proto.ProfileGames})
	if err != nil {
		return proto.Profile{}, err
	}
	evs, err := s.q.EventsOf(ctx, ids)
	if err != nil {
		return proto.Profile{}, err
	}
	byMatch := map[string][]match.Event{}
	for _, row := range evs {
		var e match.Event
		if err := json.Unmarshal(row.Payload, &e); err != nil {
			return proto.Profile{}, err
		}
		byMatch[row.MatchID] = append(byMatch[row.MatchID], e)
	}
	games := make([]*match.State, 0, len(ids))
	for _, id := range ids { // newest first
		st, err := match.Fold(byMatch[id])
		if err != nil {
			return proto.Profile{}, fmt.Errorf("fold %s: %w", id, err)
		}
		games = append(games, st)
	}
	return profile(a, pools, games), nil
}

// Replay is a finished game's public record.
func (s *Postgres) Replay(ctx context.Context, id string) (proto.Replay, error) {
	evs, err := s.Events(ctx, id)
	if err != nil {
		return proto.Replay{}, err
	}
	if len(evs) == 0 {
		return proto.Replay{}, ErrNotFound
	}
	return match.Replay(evs)
}

// CanRank reports whether an account is old enough for rated games.
func (s *Postgres) CanRank(ctx context.Context, player string, now time.Time) (bool, error) {
	a, err := s.Account(ctx, player)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && !a.Created.After(now.Add(-MinAccountAge)), err
}
