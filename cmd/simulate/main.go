// Command simulate plays many matches through the real match engine and
// store with chaos (random think times, disconnects, duplicate and
// out-of-turn messages, resumes from arbitrary points, graceful and crash
// restarts) and checks the invariants after every step:
//
//   - every match terminates;
//   - folding the stored events reproduces the live state exactly;
//   - no message to anyone contains a ship cell they may not see;
//   - stored ratings equal a recomputation from the game history.
//
// Match i uses its own PCG stream (seed, i), so any failure replays with
// -seed S -only i.
//
//	go run ./cmd/simulate -n 100000 -seed 1
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

type stats struct {
	events, messages, restarts, crashes, dupes, resumes atomic.Int64
	mu                                                  sync.Mutex
	reasons                                             map[string]int
}

func main() {
	n := flag.Int("n", 10_000, "matches")
	seed := flag.Uint64("seed", 0, "base seed (0: random, printed)")
	only := flag.Int("only", -1, "run only match i (to replay a failure)")
	accounts := flag.Int("accounts", 50, "accounts sharing the rating pools")
	flag.Parse()
	if *seed == 0 {
		*seed = rand.Uint64()
	}
	fmt.Printf("simulate -n %d -seed %d\n", *n, *seed)

	st := store.NewMemory()
	ids := make([]string, *accounts)
	for i := range ids {
		ids[i], _ = st.CreateAccount(context.Background(), fmt.Sprintf("captain%d", i))
	}
	s := &stats{reasons: map[string]int{}}
	start := time.Now()

	jobs := make(chan int)
	var failed atomic.Bool
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range jobs {
				if err := simulate(i, *seed, st, ids, s); err != nil && !failed.Swap(true) {
					fmt.Fprintf(os.Stderr, "FAIL match %d: %v\nreplay: go run ./cmd/simulate -seed %d -only %d\n", i, err, *seed, i)
				}
			}
		})
	}
	for i := range *n {
		if failed.Load() {
			break
		}
		if *only < 0 || i == *only {
			jobs <- i
		}
	}
	close(jobs)
	wg.Wait()
	if failed.Load() {
		os.Exit(1)
	}

	got, want := st.Ratings(), st.Recompute()
	if len(got) != len(want) {
		fail("ratings: %d rows stored, %d recomputed", len(got), len(want))
	}
	for k, r := range want {
		if got[k] != r {
			fail("rating %s: stored %+v, recomputed %+v", k, got[k], r)
		}
	}

	fmt.Printf("ok: %d matches, %d events, %d messages leak-checked, %d restarts (%d crashes), %d duplicate commands, %d resumes, %d rated games, %s\n",
		*n, s.events.Load(), s.messages.Load(), s.restarts.Load(), s.crashes.Load(), s.dupes.Load(), s.resumes.Load(),
		len(st.Finished), time.Since(start).Round(time.Millisecond))
	var reasons []string
	for r := range s.reasons {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	for _, r := range reasons {
		fmt.Printf("  %-8s %d\n", r, s.reasons[r])
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "FAIL "+format+"\n", args...)
	os.Exit(1)
}

// sim is one match under test: the engine, a shadow fold for checking, and
// the store it persists to.
type sim struct {
	c      *match.Core
	shadow *match.State // folded one event at a time, to leak-check each message against the state it was sent in
	st     *store.Memory
	s      *stats
	r      *rand.Rand
	now    time.Time
}

func simulate(i int, seed uint64, st *store.Memory, accounts []string, s *stats) error {
	r := rand.New(rand.NewPCG(seed, uint64(i)))
	cfg := match.Config{
		ID: fmt.Sprintf("sim%07d", i), Mode: game.Mode(r.IntN(2)), TC: []clock.TimeControl{clock.Blitz, clock.Rapid}[r.IntN(2)],
	}
	// Half the games are rated between two distinct accounts; the rest
	// involve guests or bots.
	if r.IntN(2) == 0 {
		a := r.IntN(len(accounts))
		b := (a + 1 + r.IntN(len(accounts)-1)) % len(accounts)
		cfg.Rated = true
		cfg.Seats = [2]match.Seat{{Player: accounts[a], Label: "a", Client: "ssh"}, {Player: accounts[b], Label: "b", Client: "web"}}
	} else {
		cfg.Seats = [2]match.Seat{{Player: "guest:x", Label: "x", Client: "web"}, {Player: "bot:sonar", Label: "sonar", Client: "bot"}}
	}
	// Far enough ahead that the accounts are old enough to be rated.
	now := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute)
	m := &sim{c: match.New(cfg, now, r), shadow: &match.State{}, st: st, s: s, r: r, now: now}
	m.c.Online = [2]bool{true, true}
	if err := m.commit(m.c.Log[:1]); err != nil {
		return err
	}
	// Some players are slow to place, some never do (auto-placement).
	for p := range 2 {
		if r.IntN(10) == 0 {
			continue
		}
		m.now = m.now.Add(time.Duration(r.IntN(70)) * time.Second)
		if err := m.do(m.c.Place(m.now, p, nil)); err != nil && !errors.Is(err, match.ErrHasFleet) && !errors.Is(err, match.ErrNotNow) && !errors.Is(err, match.ErrOver) {
			return err
		}
	}

	for step := 0; m.c.S.Phase != match.Over; step++ {
		if step > 2000 {
			return fmt.Errorf("no end after %d steps (phase %v, seq %d)", step, m.c.S.Phase, m.c.S.Seq)
		}
		if err := m.chaos(); err != nil {
			return err
		}
	}

	stored, err := st.Events(context.Background(), cfg.ID)
	if err != nil {
		return err
	}
	folded, err := match.Fold(stored)
	if err != nil {
		return fmt.Errorf("fold stored events: %w", err)
	}
	live := m.c.S.Hash()
	if folded.Hash() != live {
		return errors.New("stored events fold to a different state")
	}
	if m.shadow.Hash() != live {
		return errors.New("incremental fold diverged from the live state")
	}
	s.mu.Lock()
	s.reasons[m.c.S.End.Reason]++
	s.mu.Unlock()
	return nil
}

// chaos takes one random step.
func (m *sim) chaos() error {
	r, s := m.r, m.c.S
	switch k := r.IntN(100); {
	case k < 2: // restart the server
		return m.restart()
	case k < 6: // a player drops or comes back
		p := r.IntN(2)
		m.c.Online[p] = !m.c.Online[p]
		if m.c.Online[p] {
			return m.checkSnapshot(p)
		}
		return nil
	case k < 9: // a client resumes from an arbitrary point
		return m.resume()
	case k < 10 && s.Phase == match.Battle && r.IntN(20) == 0: // someone resigns
		if err := m.do(m.c.Resign(m.now, r.IntN(2))); err != nil && !errors.Is(err, match.ErrOver) {
			return err
		}
		return nil
	}
	if s.Phase != match.Battle || s.Suspended {
		m.now = m.now.Add(time.Duration(r.IntN(10)) * time.Second)
		return m.commitTick()
	}

	// The player to move thinks (now and then far too long), then fires.
	p := s.Game.Turn()
	think := time.Duration(r.ExpFloat64()*1500) * time.Millisecond
	if r.IntN(200) == 0 {
		think = time.Duration(r.IntN(300)) * time.Second
	}
	m.now = m.now.Add(think)
	var cells []game.Cell
	for _, c := range r.Perm(game.Cells) {
		if !s.Game.Board(1 - p).Shot(game.Cell(c)) {
			cells = append(cells, game.Cell(c))
		}
	}
	volley := cells[:min(s.Game.Volley(), len(cells))]
	err := m.do(m.c.Fire(m.now, p, volley))
	if err != nil && !errors.Is(err, match.ErrOver) {
		return fmt.Errorf("legal volley rejected: %w", err)
	}
	if err == nil && r.IntN(10) == 0 { // the same message again (network retry)
		m.s.dupes.Add(1)
		before := m.c.S.Shots
		dupErr := m.do(m.c.Fire(m.now, p, volley))
		if dupErr == nil {
			return errors.New("a duplicate volley was accepted")
		}
		if len(m.c.S.Shots[p]) != len(before[p]) {
			return errors.New("a rejected duplicate changed the board")
		}
	}
	return nil
}

func (m *sim) commitTick() error { return m.do(m.c.Tick(m.now), nil) }

// do persists and checks the events a command produced.
func (m *sim) do(evs []match.Event, err error) error {
	if len(evs) > 0 {
		if cerr := m.commit(m.c.Log[len(m.c.Log)-len(evs):]); cerr != nil {
			return cerr
		}
	}
	return err
}

// commit stores entries as the actor does (Finished last, with deltas) and
// leak-checks every message each viewer gets, against the state it was
// sent in.
func (m *sim) commit(entries []match.Entry) error {
	ctx := context.Background()
	var rest []match.Event
	var fin *match.Event
	for _, en := range entries {
		if en.Event.Kind == match.Finished {
			e := en.Event
			fin = &e
		} else {
			rest = append(rest, en.Event)
		}
	}
	if len(rest) > 0 {
		if err := m.st.Append(ctx, m.c.S, rest); err != nil {
			return err
		}
	}
	if fin != nil {
		end, err := m.st.Finish(ctx, m.c.S, *fin)
		if err != nil {
			return err
		}
		m.c.SetEnd(end)
		entries = m.c.Log[len(m.c.Log)-len(entries):] // views refreshed with deltas
	}
	for _, en := range entries {
		if err := m.shadow.Apply(en.Event); err != nil {
			return fmt.Errorf("shadow fold of %s: %w", en.Event.Kind, err)
		}
		m.s.events.Add(1)
		for v := range 3 {
			for _, msg := range en.Views[v] {
				m.s.messages.Add(1)
				if err := match.LeakCheck(m.shadow, v, proto.Encode(en.Event.Seq, msg)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (m *sim) checkSnapshot(v int) error {
	m.s.messages.Add(1)
	return match.LeakCheck(m.c.S, v, proto.Encode(0, match.Snapshot(m.c.S, v, m.now)))
}

// resume asks for a replay from a random point, as a reconnecting client
// with a stale or bogus lastSeq would.
func (m *sim) resume() error {
	m.s.resumes.Add(1)
	v := m.r.IntN(3)
	last := m.c.S.Seq - int64(m.r.IntN(40)) + 5
	msgs, seqs, ok := m.c.Since(v, last)
	if !ok {
		return m.checkSnapshot(v)
	}
	prev := last
	for i, msg := range msgs {
		if seqs[i] <= last || seqs[i] < prev {
			return fmt.Errorf("replay from %d out of order: %v", last, seqs)
		}
		prev = seqs[i]
		m.s.messages.Add(1)
		// Replayed now, so judged against the state now: stricter would be
		// the state then, which commit already checked.
		if err := match.LeakCheck(m.c.S, v, proto.Encode(seqs[i], msg)); err != nil {
			return err
		}
	}
	return nil
}

// restart stops the "server" (gracefully or not), lets time pass, and
// rebuilds the match from the store alone.
func (m *sim) restart() error {
	m.s.restarts.Add(1)
	if m.r.IntN(2) == 0 {
		if err := m.do(m.c.Suspend(m.now), nil); err != nil {
			return err
		}
	} else {
		m.s.crashes.Add(1)
	}
	m.now = m.now.Add(time.Duration(m.r.IntN(600)) * time.Second)
	stored, err := m.st.Events(context.Background(), m.c.S.Config.ID)
	if err != nil {
		return err
	}
	online := m.c.Online
	c, fresh, err := match.Restore(stored, m.now, m.r)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if plain, err := match.Fold(append(append([]match.Event(nil), stored...), fresh...)); err != nil || plain.Hash() != c.S.Hash() {
		return fmt.Errorf("restore differs from a plain fold: %w", err)
	}
	// The shadow restarts from the store too.
	m.shadow, _ = match.Fold(stored)
	m.c, m.c.Online = c, online
	return m.commit(c.Log[len(c.Log)-len(fresh):])
}
