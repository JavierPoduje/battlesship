package match_test

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

type recorder struct {
	mu   sync.Mutex
	msgs []proto.Envelope
}

func (r *recorder) Send(e proto.Envelope) { r.mu.Lock(); r.msgs = append(r.msgs, e); r.mu.Unlock() }

func (r *recorder) last(t string) (proto.Message, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.msgs) - 1; i >= 0; i-- {
		if r.msgs[i].T == t {
			m, err := proto.Decode(r.msgs[i])
			return m, err == nil
		}
	}
	return nil, false
}

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func start(t *testing.T) (*match.Actor, *clock.Fake, *store.Memory, chan string) {
	t.Helper()
	clk := clock.NewFake(t0)
	st := store.NewMemory()
	cfg := match.Config{ID: "ACTORTST", Mode: game.Classic, TC: clock.Blitz, Seats: [2]match.Seat{
		{Player: "guest:a", Label: "a", Client: "ssh"}, {Player: "guest:b", Label: "b", Client: "web"},
	}}
	c := match.New(cfg, t0, rand.New(rand.NewPCG(1, 1)))
	ended := make(chan string, 1)
	a := match.Start(c, match.Options{Clock: clk, Store: st, Pending: []match.Event{c.Log[0].Event}, OnEnd: func(s match.Summary) { ended <- s.Config.ID }})
	return a, clk, st, ended
}

func TestActorControllerAndAbandon(t *testing.T) {
	a, clk, st, ended := start(t)
	p0, p1, p0b, spec := &recorder{}, &recorder{}, &recorder{}, &recorder{}
	a.Attach(p0, 0, -1)
	a.Attach(p1, 1, -1)
	a.Attach(spec, match.Spectator, -1)
	a.Place(p0, nil)
	a.Place(p1, nil)
	a.Sync()
	if m, _ := spec.last("match.event"); m.(proto.MatchEvent).Kind != "battle_started" {
		t.Fatalf("spectator's last event %+v", m)
	}

	// A second terminal for player 0 takes control; the first goes read-only.
	a.Attach(p0b, 0, 0)
	a.Fire(p0, []game.Cell{0})
	a.Sync()
	if m, _ := p0.last("error"); m == nil || m.(proto.Error).Code != "not_controller" {
		t.Fatalf("read-only client fired: %+v", m)
	}
	a.Fire(p0b, []game.Cell{0})
	a.Fire(p0b, []game.Cell{1}) // duplicate-ish: not your turn now
	a.Sync()
	if m, _ := p0b.last("error"); m == nil || m.(proto.Error).Code != "not_your_turn" {
		t.Fatalf("second shot: %+v", m)
	}

	// Player 1 leaves; their clock runs out; they lose by abandon.
	a.Detach(p1)
	a.Sync()
	clk.Advance(3 * time.Minute)
	select {
	case id := <-ended:
		if id != "ACTORTST" {
			t.Fatal(id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("match did not end on the flag")
	}
	<-a.Done()
	m, _ := spec.last("match.event")
	if r := m.(proto.MatchEvent).Result; r == nil || r.Reason != "abort" && r.Reason != "abandon" {
		t.Fatalf("result %+v", r)
	}
	evs, _ := st.Events(context.Background(), "ACTORTST")
	if evs[len(evs)-1].Kind != match.Finished {
		t.Fatal("finish not stored")
	}
	if live, _ := st.Live(context.Background()); len(live) != 0 {
		t.Fatalf("still live: %v", live)
	}
}

func TestActorSuspendAndRestore(t *testing.T) {
	a, clk, st, _ := start(t)
	p0, p1 := &recorder{}, &recorder{}
	a.Attach(p0, 0, -1)
	a.Attach(p1, 1, -1)
	a.Place(p0, nil)
	a.Place(p1, nil)
	a.Sync()
	clk.Advance(5 * time.Second)
	a.Fire(p0, []game.Cell{0})
	a.Suspend()

	evs, _ := st.Events(context.Background(), "ACTORTST")
	if evs[len(evs)-1].Kind != match.Suspended {
		t.Fatalf("last stored event %s", evs[len(evs)-1].Kind)
	}
	clk.Advance(time.Hour)
	c, fresh, err := match.Restore(evs, clk.Now(), rand.New(rand.NewPCG(2, 2)))
	if err != nil {
		t.Fatal(err)
	}
	b := match.Start(c, match.Options{Clock: clk, Store: st, Pending: fresh})
	q1 := &recorder{}
	b.Attach(q1, 1, 3) // resume from seq 3: gets the missed events, not a snapshot
	b.Sync()
	if _, ok := q1.last("match.snapshot"); ok {
		t.Fatal("got a snapshot instead of a replay")
	}
	var replayed proto.MatchEvent
	for _, e := range q1.msgs {
		if e.Seq > 0 {
			m, _ := proto.Decode(e)
			replayed = m.(proto.MatchEvent)
		}
	}
	if replayed.Kind != "resumed" || replayed.Clock.Running != 1 {
		t.Fatalf("last replayed event %+v", replayed)
	}
	b.Fire(q1, []game.Cell{0})
	b.Sync()
	if _, ok := q1.last("error"); ok {
		t.Fatal("restored match rejected a legal shot")
	}
}
