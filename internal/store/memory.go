package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"sync"

	"github.com/JavierPoduje/battlesship/internal/auth"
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
	handles  map[string]string    // callsign → id
	keys     map[string][2]string // fingerprint → id, handle
}

// FinishedGame is what Memory remembers about a finished rated game.
type FinishedGame struct {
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
		handles: map[string]string{}, keys: map[string][2]string{},
	}
}

// CreateAccount returns a fresh account id.
func (m *Memory) CreateAccount(_ context.Context, handle string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	return fmt.Sprintf("acct-%d-%s", m.nextID, handle), nil
}

// AccountByKey finds the account an SSH key belongs to.
func (m *Memory) AccountByKey(_ context.Context, fingerprint string) (id, handle string, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.keys[fingerprint]
	return a[0], a[1], ok, nil
}

// Claim creates an account with this callsign and binds the SSH key to it.
func (m *Memory) Claim(_ context.Context, handle, fingerprint, _ string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.handles[handle]; taken {
		return "", auth.ErrCallsignTaken
	}
	if _, linked := m.keys[fingerprint]; linked {
		return "", ErrKeyLinked
	}
	m.nextID++
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", m.nextID)
	m.handles[handle] = id
	m.keys[fingerprint] = [2]string{id, handle}
	return id, nil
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
func (m *Memory) Finish(_ context.Context, st *match.State, e match.Event) ([2]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := st.Config
	var deltas [2]int
	if rated(st, e) {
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
			Players: [2]string{c.Seats[0].Player, c.Seats[1].Player}, Pool: c.Mode,
			Winner: e.End.Winner, Before: before, After: after, Deltas: deltas,
		})
	}
	end := *e.End
	end.Deltas = deltas
	e.End = &end
	if err := m.appendLocked(c.ID, e); err != nil {
		return [2]int{}, err
	}
	for i, id := range m.live {
		if id == c.ID {
			m.live = append(m.live[:i], m.live[i+1:]...)
			break
		}
	}
	return deltas, nil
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
