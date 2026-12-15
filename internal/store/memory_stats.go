package store

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

func (m *Memory) eligibleLocked(c match.Config, at time.Time) bool {
	var created [2]time.Time
	for p := range 2 {
		a, ok := m.accounts[c.Seats[p].Player]
		if !ok {
			return false
		}
		created[p] = a.Created
	}
	pair := 0
	for _, g := range m.Finished {
		same := (g.Players[0] == c.Seats[0].Player && g.Players[1] == c.Seats[1].Player) ||
			(g.Players[0] == c.Seats[1].Player && g.Players[1] == c.Seats[0].Player)
		if same && g.At.After(at.Add(-24*time.Hour)) {
			pair++
		}
	}
	return eligible(created, pair, at)
}

// standingsLocked is every account's rating row in a pool (those with games).
func (m *Memory) standingsLocked(pool game.Mode) map[string]standing {
	out := map[string]standing{}
	for _, g := range m.Finished {
		if g.Pool != pool {
			continue
		}
		for p, id := range g.Players {
			a, ok := m.accounts[id]
			if !ok {
				continue
			}
			s := out[id]
			s.id, s.handle, s.r = id, a.Handle, m.ratingLocked(id, pool)
			s.games++
			if g.Winner == p {
				s.wins++
			} else {
				s.losses++
			}
			out[id] = s
		}
	}
	return out
}

// Leaderboard is a pool's top players.
func (m *Memory) Leaderboard(_ context.Context, pool game.Mode) (proto.Leaderboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leaderboardLocked(pool), nil
}

func (m *Memory) leaderboardLocked(pool game.Mode) proto.Leaderboard {
	var all []standing
	for _, s := range m.standingsLocked(pool) {
		all = append(all, s)
	}
	return leaderboard(pool, all)
}

// Profile is a player's public page, by callsign.
func (m *Memory) Profile(_ context.Context, handle string) (proto.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var a *Account
	for _, x := range m.accounts {
		if strings.EqualFold(x.Handle, handle) {
			a = x
		}
	}
	if a == nil {
		return proto.Profile{}, ErrNotFound
	}
	var pools []proto.PoolStats
	for _, pool := range []game.Mode{game.Classic, game.Salvo} {
		s, ok := m.standingsLocked(pool)[a.ID]
		if !ok {
			continue
		}
		var h []proto.RatingPoint
		for _, g := range m.Finished {
			for p, id := range g.Players {
				if id == a.ID && g.Pool == pool {
					h = append(h, proto.RatingPoint{At: g.At.UnixMilli(), Rating: int(math.Round(g.After[p].R))})
				}
			}
		}
		pools = append(pools, poolStats(pool, s, rankOf(m.leaderboardLocked(pool), a.Handle), h))
	}
	var games []*match.State
	m.matchesOfLocked(a.ID, func(mid string, _ *match.Event, _ int) {
		evs := make([]match.Event, len(m.events[mid]))
		for i, b := range m.events[mid] {
			if json.Unmarshal(b, &evs[i]) != nil {
				return
			}
		}
		if st, err := match.Fold(evs); err == nil && st.Phase == match.Over {
			games = append(games, st)
		}
	})
	slices.SortFunc(games, func(x, y *match.State) int { return y.LastAt.Compare(x.LastAt) })
	return profile(*a, pools, games[:min(len(games), proto.ProfileGames)]), nil
}

// Replay is a finished game's public record.
func (m *Memory) Replay(ctx context.Context, id string) (proto.Replay, error) {
	evs, err := m.Events(ctx, id)
	if err != nil {
		return proto.Replay{}, err
	}
	if len(evs) == 0 {
		return proto.Replay{}, ErrNotFound
	}
	return match.Replay(evs)
}

// CanRank reports whether an account is old enough for rated games.
func (m *Memory) CanRank(_ context.Context, player string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[player]
	return ok && !a.Created.After(now.Add(-MinAccountAge)), nil
}
