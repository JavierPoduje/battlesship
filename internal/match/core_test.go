package match

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func cfg(mode game.Mode) Config {
	return Config{ID: "TESTMTCH", Mode: mode, TC: clock.Blitz, Rated: true, Seats: [2]Seat{
		{Player: "a", Label: "kestrel", Client: "ssh"}, {Player: "b", Label: "vexer", Client: "web"},
	}}
}

func rng(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, seed)) }

// checkAll asserts the two invariants every test shares: the log folds back
// to the same state, and nothing any viewer was sent leaks a ship.
func checkAll(t *testing.T, c *Core) {
	t.Helper()
	var evs []Event
	for _, en := range c.Log {
		evs = append(evs, en.Event)
	}
	folded, err := Fold(evs)
	if err != nil {
		t.Fatalf("fold: %v", err)
	}
	if folded.Hash() != c.S.Hash() {
		t.Fatal("folding the log gives a different state")
	}
	// Leaks are judged against the state when each message was sent.
	replay := &State{}
	for _, en := range c.Log {
		if err := replay.Apply(en.Event); err != nil {
			t.Fatal(err)
		}
		for v := range 3 {
			for _, m := range en.Views[v] {
				if err := LeakCheck(replay, v, proto.Encode(en.Event.Seq, m)); err != nil {
					t.Fatalf("event %d: %v", en.Event.Seq, err)
				}
			}
			if en.Event.Seq%10 != 0 && en.Event.Seq != c.S.Seq {
				continue // snapshots are O(game): spot-check them
			}
			if err := LeakCheck(replay, v, proto.Encode(0, Snapshot(replay, v, en.Event.At))); err != nil {
				t.Fatalf("snapshot after %d: %v", en.Event.Seq, err)
			}
		}
	}
}

func playOut(t *testing.T, c *Core, r *rand.Rand, now time.Time) time.Time {
	t.Helper()
	for c.S.Phase == Battle {
		now = now.Add(time.Duration(r.IntN(3000)) * time.Millisecond)
		p := c.S.Game.Turn()
		var cells []game.Cell
		for _, i := range r.Perm(game.Cells) {
			if !c.S.Game.Board(1 - p).Shot(game.Cell(i)) {
				cells = append(cells, game.Cell(i))
			}
		}
		if _, err := c.Fire(now, p, cells[:c.S.Game.Volley()]); err != nil && !errors.Is(err, ErrOver) {
			t.Fatal(err)
		}
	}
	return now
}

func TestFullGames(t *testing.T) {
	r := rng(1)
	for _, mode := range []game.Mode{game.Classic, game.Salvo} {
		for range 50 {
			c := New(cfg(mode), t0, r)
			c.Online = [2]bool{true, true}
			l := game.RandomLayout(r)
			if _, err := c.Place(t0.Add(time.Second), 0, &l); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Place(t0.Add(2*time.Second), 0, &l); !errors.Is(err, ErrHasFleet) {
				t.Fatalf("second placement: %v", err)
			}
			if _, err := c.Place(t0.Add(3*time.Second), 1, nil); err != nil {
				t.Fatal(err)
			}
			if c.S.Phase != Battle {
				t.Fatalf("phase %v after both placed", c.S.Phase)
			}
			if _, err := c.Fire(t0.Add(4*time.Second), 1, []game.Cell{0}); !errors.Is(err, game.ErrNotYourTurn) {
				t.Fatalf("out of turn: %v", err)
			}
			playOut(t, c, r, t0.Add(4*time.Second))
			if c.S.Phase == Over && c.S.End.Reason == "sunk" && !c.S.End.Rated {
				t.Fatal("a game played to the end is unrated")
			}
			checkAll(t, c)
		}
	}
}

func TestPlacementTimeoutAutoPlaces(t *testing.T) {
	c := New(cfg(game.Classic), t0, rng(2))
	if d, _ := c.Deadline(); !d.Equal(t0.Add(PlacementTime)) {
		t.Fatalf("deadline %v", d)
	}
	if evs := c.Tick(t0.Add(PlacementTime - time.Millisecond)); len(evs) != 0 {
		t.Fatal("auto-placed early")
	}
	evs := c.Tick(t0.Add(PlacementTime + 5*time.Second))
	if len(evs) != 2 || !evs[0].Auto || c.S.Phase != Battle || !c.S.TurnAt.Equal(t0.Add(PlacementTime)) {
		t.Fatalf("auto-place: %d events, phase %v, battle at %v", len(evs), c.S.Phase, c.S.TurnAt)
	}
	checkAll(t, c)
}

func battle(t *testing.T, seed uint64) *Core {
	t.Helper()
	c := New(cfg(game.Classic), t0, rng(seed))
	c.Online = [2]bool{true, true}
	_, _ = c.Place(t0, 0, nil)
	_, _ = c.Place(t0, 1, nil)
	return c
}

func TestAbortWhenFirstShotNeverComes(t *testing.T) {
	c := battle(t, 3)
	c.Tick(t0.Add(AbortAfter - time.Millisecond))
	if c.S.Phase != Battle {
		t.Fatal("aborted early")
	}
	c.Tick(t0.Add(time.Hour))
	if c.S.End == nil || c.S.End.Reason != "abort" || c.S.End.Winner != -1 || c.S.End.Rated {
		t.Fatalf("end %+v", c.S.End)
	}
	if !c.S.LastAt.Equal(t0.Add(AbortAfter)) {
		t.Fatalf("abort stamped %v, want the deadline", c.S.LastAt)
	}
	checkAll(t, c)
}

// Fires so each side has two shots, then lets player 0's flag fall.
func TestFlagFall(t *testing.T) {
	for _, online := range []bool{true, false} {
		c := battle(t, 4)
		now := t0
		for i := range 4 {
			now = now.Add(time.Second)
			p := i % 2
			for cell := range game.Cell(game.Cells) {
				if !c.S.Game.Board(1 - p).Shot(cell) {
					if _, err := c.Fire(now, p, []game.Cell{cell}); err != nil {
						t.Fatal(err)
					}
					break
				}
			}
		}
		c.Online[0] = online
		flagAt, _ := c.Deadline()
		if late, err := c.Fire(flagAt.Add(time.Millisecond), 0, []game.Cell{99}); !errors.Is(err, ErrOver) || len(late) != 1 {
			t.Fatalf("a shot after the flag: %v, %d events", err, len(late))
		}
		want := map[bool]string{true: "timeout", false: "abandon"}[online]
		if e := c.S.End; e.Reason != want || e.Winner != 1 || !c.S.LastAt.Equal(flagAt) {
			t.Fatalf("end %+v at %v, want %s by player 1 at %v", e, c.S.LastAt, want, flagAt)
		}
		checkAll(t, c)
	}
}

func TestResign(t *testing.T) {
	c := battle(t, 5)
	_, _ = c.Resign(t0.Add(time.Second), 0)
	if e := c.S.End; e.Winner != 1 || e.Reason != "resign" || e.Rated {
		t.Fatalf("end %+v (resigning before two shots each is unrated)", e)
	}
	if _, err := c.Resign(t0.Add(2*time.Second), 1); !errors.Is(err, ErrOver) {
		t.Fatalf("resign twice: %v", err)
	}
	p := New(cfg(game.Classic), t0, rng(5))
	_, _ = p.Resign(t0, 1)
	if p.S.End.Reason != "abort" {
		t.Fatalf("resign in placement: %+v", p.S.End)
	}
}

// A graceful restart and a crash both credit the downtime to the clocks.
func TestDowntimeIsCredited(t *testing.T) {
	for _, graceful := range []bool{true, false} {
		c := battle(t, 6)
		_, _ = c.Fire(t0.Add(10*time.Second), 0, []game.Cell{0})
		before := c.S.Bank.Left(1, t0.Add(20*time.Second)) // player 1 has thought for 10 s
		var evs []Event
		if graceful {
			c.Suspend(t0.Add(20 * time.Second))
		}
		for _, en := range c.Log {
			evs = append(evs, en.Event)
		}
		back := t0.Add(time.Hour)
		r, fresh, err := Restore(evs, back, rng(7))
		if err != nil || len(fresh) != 1 || fresh[0].Kind != Resumed {
			t.Fatalf("restore: %v %v", fresh, err)
		}
		got := r.S.Bank.Left(1, back)
		want := before
		if !graceful {
			want = c.S.Bank.Left(1, t0.Add(10*time.Second)) // crash: frozen at the last event
		}
		if got != want {
			t.Fatalf("graceful=%v: player 1 has %v after the restart, want %v", graceful, got, want)
		}
		if r.S.Bank.Running() != 1 {
			t.Fatal("player 1's clock is not running after the restart")
		}
		checkAll(t, r)
	}
}

func TestSinceReplaysOrRefuses(t *testing.T) {
	c := battle(t, 8)
	_, _ = c.Fire(t0.Add(time.Second), 0, []game.Cell{0})
	msgs, seqs, ok := c.Since(Spectator, 1)
	if !ok || len(msgs) != len(seqs) || msgs[len(msgs)-1].Kind != "volley" {
		t.Fatalf("since 1: %v %v %v", msgs, seqs, ok)
	}
	if _, _, ok := c.Since(0, c.S.Seq+1); ok {
		t.Fatal("replayed from the future")
	}
}

// The leak check itself must catch leaks, or every green run means nothing.
func TestLeakCheckCatchesLeaks(t *testing.T) {
	c := battle(t, 9)
	s := c.S
	theirs := s.Layouts[1]
	hidden, _ := theirs[game.Carrier].Cells()
	for name, m := range map[string]proto.Message{
		"opponent layout": proto.MatchEvent{Layout: proto.FromLayout(theirs)},
		"one hidden ship": proto.MatchEvent{Shots: []proto.Shot{{Cell: "A1", Sunk: &[]proto.Ship{proto.FromShip(theirs[game.Carrier])}[0]}}},
		"hidden cell":     proto.Error{Message: "x", Ref: hidden[2].String()},
		"spectator own":   proto.MatchEvent{Layout: proto.FromLayout(s.Layouts[0])},
	} {
		v := 0
		if name == "spectator own" {
			v = Spectator
		}
		if err := LeakCheck(s, v, proto.Encode(0, m)); err == nil {
			t.Errorf("%s: not caught", name)
		}
	}
	if err := LeakCheck(s, 0, proto.Encode(0, proto.MatchEvent{Layout: proto.FromLayout(s.Layouts[0])})); err != nil {
		t.Errorf("own layout flagged: %v", err)
	}
}
