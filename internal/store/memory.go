package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"sync"
	"time"

	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/rating"
)

// Memory is the in-process store for tests and the simulator. Events are
// kept JSON-encoded, as Postgres keeps them, so a restore from Memory goes
// through the same decoding.
type Memory struct {
	mu       sync.Mutex
	events   map[string][][]byte
	live     []string
	ratings  map[string]rating.Rating // player|pool
	Finished []FinishedGame           // in finish order
	nextID   int
	accounts map[string]*Account // id → account
	keys     map[string]*memKey  // fingerprint → key
	sessions map[string]*memSession
	codes    map[string]*memCode
	admins   map[string]bool
	banned   map[string]bool
	reports  []*memReport
}

// FinishedGame is what Memory remembers about a finished rated game.
type FinishedGame struct {
	ID      string
	At      time.Time
	Players [2]string
	Pool    game.Mode
	Winner  int
	Before  [2]rating.Rating
	After   [2]rating.Rating
	Deltas  [2]int
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{
		events: map[string][][]byte{}, ratings: map[string]rating.Rating{},
		accounts: map[string]*Account{}, keys: map[string]*memKey{},
		sessions: map[string]*memSession{}, codes: map[string]*memCode{},
	}
}

func (m *Memory) appendLocked(id string, e match.Event) error {
	if want := int64(len(m.events[id]) + 1); e.Seq != want {
		return fmt.Errorf("memory: match %s event %d, want %d", id, e.Seq, want)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if e.Kind == match.Created {
		m.live = append(m.live, id)
	}
	m.events[id] = append(m.events[id], b)
	return nil
}

// Append implements match.Store.
func (m *Memory) Append(_ context.Context, st *match.State, evs []match.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range evs {
		if err := m.appendLocked(st.Config.ID, e); err != nil {
			return err
		}
	}
	return nil
}

// Finish implements match.Store.
func (m *Memory) Finish(_ context.Context, st *match.State, e match.Event) (match.End, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := st.Config
	var deltas [2]int
	end := *e.End
	end.Rated = rated(st, e) && m.eligibleLocked(c, e.At)
	if end.Rated {
		var before [2]rating.Rating
		for p := range 2 {
			before[p] = m.ratingLocked(c.Seats[p].Player, c.Mode)
		}
		after := Rate(before, e.End.Winner)
		for p := range 2 {
			m.ratings[key(c.Seats[p].Player, c.Mode)] = after[p]
			deltas[p] = Delta(before[p], after[p])
		}
		m.Finished = append(m.Finished, FinishedGame{
			ID: c.ID, At: e.At, Players: [2]string{c.Seats[0].Player, c.Seats[1].Player}, Pool: c.Mode,
			Winner: e.End.Winner, Before: before, After: after, Deltas: deltas,
		})
	}
	end.Deltas = deltas
	e.End = &end
	if err := m.appendLocked(c.ID, e); err != nil {
		return match.End{}, err
	}
	for i, id := range m.live {
		if id == c.ID {
			m.live = append(m.live[:i], m.live[i+1:]...)
			break
		}
	}
	return end, nil
}

func key(player string, pool game.Mode) string { return player + "|" + pool.String() }

func (m *Memory) ratingLocked(player string, pool game.Mode) rating.Rating {
	if r, ok := m.ratings[key(player, pool)]; ok {
		return r
	}
	return rating.Default
}

// Rating implements the hub's store.
func (m *Memory) Rating(_ context.Context, player string, pool game.Mode) (rating.Rating, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ratingLocked(player, pool), nil
}

// Ratings returns every stored rating, keyed "player|pool".
func (m *Memory) Ratings() map[string]rating.Rating {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]rating.Rating, len(m.ratings))
	for k, v := range m.ratings {
		out[k] = v
	}
	return out
}

// Live implements the hub's store.
func (m *Memory) Live(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.live...), nil
}

// Events implements the hub's store.
func (m *Memory) Events(_ context.Context, id string) ([]match.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]match.Event, len(m.events[id]))
	for i, b := range m.events[id] {
		if err := json.Unmarshal(b, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Recompute replays every finished rated game from default ratings and
// returns the ratings that must result. The simulator compares it with
// Ratings: the stored rows must equal a recomputation from history.
func (m *Memory) Recompute() map[string]rating.Rating {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]rating.Rating{}
	get := func(k string) rating.Rating {
		if r, ok := out[k]; ok {
			return r
		}
		return rating.Default
	}
	for _, g := range m.Finished {
		k := [2]string{key(g.Players[0], g.Pool), key(g.Players[1], g.Pool)}
		after := Rate([2]rating.Rating{get(k[0]), get(k[1])}, g.Winner)
		out[k[0]], out[k[1]] = after[0], after[1]
	}
	return out
}

func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
