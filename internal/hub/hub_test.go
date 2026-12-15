package hub

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/bot"
	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

var t0 = time.Date(2100, 1, 1, 12, 0, 0, 0, time.UTC) // after the test accounts are old enough to be rated

// player is a test client: a bot plays for it, and it records everything.
type player struct {
	mu   sync.Mutex
	msgs []proto.Envelope
	auto *bot.Client
	s    *Session
}

func (p *player) Send(e proto.Envelope) {
	p.mu.Lock()
	p.msgs = append(p.msgs, e)
	p.mu.Unlock()
	if p.auto != nil {
		p.auto.Send(e)
	}
}

func (p *player) last(t string) proto.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.msgs) - 1; i >= 0; i-- {
		if p.msgs[i].T == t {
			m, _ := proto.Decode(p.msgs[i])
			return m
		}
	}
	return nil
}

func (p *player) result() *proto.Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.msgs {
		if e.T == "match.event" {
			m, _ := proto.Decode(e)
			if r := m.(proto.MatchEvent).Result; r != nil {
				return r
			}
		}
	}
	return nil
}

func newHub(t *testing.T, st *store.Memory, clk *clock.Fake) *Hub {
	t.Helper()
	return New(Options{Clock: clk, Store: st})
}

// join connects a client; with autoplay a Sonar bot plays for it.
func join(h *Hub, clk clock.Clock, id proto.Identity, kind string, autoplay bool) *player {
	p := &player{}
	if autoplay {
		p.auto = bot.NewClient(bot.Sonar{}, clk, rand.New(rand.NewPCG(1, 2)), func(m proto.Message) { h.handle(p.s, m) })
	}
	p.s = h.Connect(id, kind, p)
	return p
}

func send(h *Hub, p *player, m proto.Message) { h.Handle(p.s, proto.Encode(0, m)) }

// settle lets every actor drain its inbox.
func settle(h *Hub) {
	h.mu.Lock()
	as := make([]*match.Actor, 0, len(h.actors))
	for _, a := range h.actors {
		as = append(as, a)
	}
	h.mu.Unlock()
	for _, a := range as {
		a.Sync()
	}
}

// run advances time until every match has ended.
func run(t *testing.T, h *Hub, clk *clock.Fake) {
	t.Helper()
	for range 20_000 {
		settle(h)
		h.mu.Lock()
		n := len(h.actors)
		h.mu.Unlock()
		if n == 0 {
			return
		}
		clk.Advance(100 * time.Millisecond)
	}
	t.Fatal("matches never ended")
}

func TestQuickPlayFallsBackToABot(t *testing.T) {
	clk, st := clock.NewFake(t0), store.NewMemory()
	h := newHub(t, st, clk)
	p := join(h, clk, proto.Identity{ID: "guest:a", Label: "a", Guest: true}, "web", true)
	if p.last("hello") == nil {
		t.Fatal("no hello")
	}
	send(h, p, proto.QueueJoin{Mode: "classic", TC: "2+1"})
	clk.Advance(BotFallback - time.Second)
	h.Tick()
	if h.Presence().AtSea != 0 {
		t.Fatal("bot came early")
	}
	clk.Advance(time.Second)
	h.Tick()
	if pr := h.Presence(); pr.AtSea != 1 || pr.Online != 1 || pr.Web != 1 {
		t.Fatalf("presence %+v (bots must not count)", pr)
	}
	run(t, h, clk)
	r := p.result()
	if r == nil || r.Rated || r.Reason != "sunk" {
		t.Fatalf("result %+v", r)
	}
}

func TestRankedWindowWidens(t *testing.T) {
	clk, st := clock.NewFake(t0), store.NewMemory()
	h := newHub(t, st, clk)
	ctx := context.Background()
	guest := join(h, clk, proto.Identity{ID: "guest:g", Guest: true}, "ssh", false)
	send(h, guest, proto.QueueJoin{Mode: "classic", TC: "5+3", Ranked: true})
	if e, _ := guest.last("error").(proto.Error); e.Code != "account_required" {
		t.Fatalf("guest in ranked: %+v", e)
	}

	a, _ := st.CreateAccount(ctx, "a")
	b, _ := st.CreateAccount(ctx, "b")
	// Give b a 1600-ish rating: a few rated wins over a third account.
	c, _ := st.CreateAccount(ctx, "c")
	for i := range 2 {
		seedWin(t, st, b, c, i)
	}
	rb, _ := st.Rating(ctx, b, game.Classic)
	if rb.R < 1560 {
		t.Fatalf("setup: b at %.0f", rb.R)
	}
	pa := join(h, clk, proto.Identity{ID: a, Label: "a"}, "ssh", true)
	pb := join(h, clk, proto.Identity{ID: b, Label: "b"}, "web", true)
	send(h, pa, proto.QueueJoin{Mode: "classic", TC: "5+3", Ranked: true})
	send(h, pb, proto.QueueJoin{Mode: "classic", TC: "5+3", Ranked: true})
	if h.Presence().AtSea != 0 {
		t.Fatal("matched across a gap wider than the window")
	}
	for range 60 { // a whole minute: ranked never falls back to a bot
		clk.Advance(time.Second)
		h.Tick()
		if h.Presence().AtSea == 1 {
			break
		}
	}
	if h.Presence().AtSea != 1 {
		t.Fatal("window never widened enough")
	}
	run(t, h, clk)
	if r := pa.result(); r == nil || !r.Rated || r.Deltas == [2]int{} {
		t.Fatalf("ranked result %+v", r)
	}
}

// seedWin records a rated win of w over l directly through a match core.
func seedWin(t *testing.T, st *store.Memory, w, l string, i int) {
	t.Helper()
	cfg := match.Config{
		ID: "SEED000" + string(rune('a'+i)), Mode: game.Classic, TC: clock.Blitz, Rated: true,
		Seats: [2]match.Seat{{Player: w, Label: "w", Client: "web"}, {Player: l, Label: "l", Client: "web"}},
	}
	c := match.New(cfg, t0, rand.New(rand.NewPCG(9, 9)))
	_ = st.Append(context.Background(), c.S, []match.Event{c.Log[0].Event})
	evs, _ := c.Place(t0, 0, nil)
	more, _ := c.Place(t0, 1, nil)
	evs = append(evs, more...)
	for i := range 2 { // two shots each, then player 1 resigns: rated
		for p := range 2 {
			x, _ := c.Fire(t0.Add(time.Duration(4*i+p)*time.Second), p, []game.Cell{game.Cell(10*i + p)})
			evs = append(evs, x...)
		}
	}
	_ = st.Append(context.Background(), c.S, evs)
	fin, _ := c.Resign(t0.Add(time.Minute), 1)
	if _, err := st.Finish(context.Background(), c.S, fin[0]); err != nil {
		t.Fatal(err)
	}
}

func TestRoomsAndSpectators(t *testing.T) {
	clk, st := clock.NewFake(t0), store.NewMemory()
	h := newHub(t, st, clk)
	host := join(h, clk, proto.Identity{ID: "guest:h", Guest: true}, "ssh", true)
	guest := join(h, clk, proto.Identity{ID: "guest:j", Guest: true}, "web", true)
	watcher := join(h, clk, proto.Identity{ID: "guest:w", Guest: true}, "web", false)
	send(h, host, proto.RoomCreate{Mode: "salvo", TC: "2+1"})
	closed := host.last("room.status").(proto.RoomStatus).Code
	send(h, host, proto.QueueLeave{})
	send(h, guest, proto.RoomJoin{Code: closed})
	if e, _ := guest.last("error").(proto.Error); e.Code != "no_room" {
		t.Fatalf("joined a closed room: %+v", e)
	}
	send(h, host, proto.RoomCreate{Mode: "salvo", TC: "2+1"})
	code := host.last("room.status").(proto.RoomStatus).Code
	send(h, host, proto.RoomJoin{Code: code})
	if e, _ := host.last("error").(proto.Error); e.Code != "own_room" {
		t.Fatalf("joined own room: %+v", e)
	}
	send(h, guest, proto.RoomJoin{Code: string(code[0]|0x20) + code[1:]}) // any case
	settle(h)
	snap, ok := host.last("match.snapshot").(proto.MatchSnapshot)
	if !ok || snap.Mode != "salvo" || snap.You < 0 {
		t.Fatalf("host snapshot %+v", snap)
	}
	send(h, watcher, proto.Spectate{Match: snap.Match})
	settle(h)
	if ws, _ := watcher.last("match.snapshot").(proto.MatchSnapshot); ws.You != -1 || len(ws.Own) != 0 {
		t.Fatalf("spectator snapshot %+v", ws)
	}
	send(h, watcher, proto.Fire{Cells: []string{"A1"}})
	if e, _ := watcher.last("error").(proto.Error); e.Code != "no_match" {
		t.Fatalf("spectator fired: %+v", e)
	}
	run(t, h, clk)
	if watcher.result() == nil {
		t.Fatal("spectator never saw the end")
	}
}

// A server restart mid-game: shut down, start a new hub on the same store,
// restore, reconnect, and the game finishes.
func TestRestartMidGame(t *testing.T) {
	clk, st := clock.NewFake(t0), store.NewMemory()
	h := newHub(t, st, clk)
	a := join(h, clk, proto.Identity{ID: "guest:a", Guest: true}, "ssh", true)
	b := join(h, clk, proto.Identity{ID: "guest:b", Guest: true}, "web", true)
	send(h, a, proto.QueueJoin{Mode: "classic", TC: "2+1"})
	send(h, b, proto.QueueJoin{Mode: "classic", TC: "2+1"})
	for range 100 {
		settle(h)
		clk.Advance(200 * time.Millisecond)
	}
	h.Shutdown()
	live, _ := st.Live(context.Background())
	if len(live) != 1 {
		t.Fatalf("live after shutdown: %v", live)
	}

	clk.Advance(10 * time.Minute) // downtime: longer than the whole time control
	h2 := newHub(t, st, clk)
	if err := h2.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	a2 := join(h2, clk, proto.Identity{ID: "guest:a", Guest: true}, "ssh", true)
	b2 := join(h2, clk, proto.Identity{ID: "guest:b", Guest: true}, "web", true)
	settle(h2)
	if s, ok := a2.last("match.snapshot").(proto.MatchSnapshot); !ok || s.Phase == "finished" {
		t.Fatalf("reconnect snapshot %+v", s)
	}
	run(t, h2, clk)
	r := b2.result()
	if r == nil || r.Reason == "timeout" || r.Reason == "abandon" {
		t.Fatalf("the downtime cost someone the game: %+v", r)
	}
}

func TestRankedNeedsADayOldAccount(t *testing.T) {
	clk, st := clock.NewFake(time.Now()), store.NewMemory()
	h := newHub(t, st, clk)
	a, _ := st.CreateAccount(context.Background(), "fresh")
	p := join(h, clk, proto.Identity{ID: a, Label: "fresh"}, "ssh", true)
	send(h, p, proto.QueueJoin{Mode: "classic", TC: "5+3", Ranked: true})
	if e, _ := p.last("error").(proto.Error); e.Code != "account_too_new" {
		t.Fatalf("new account in ranked: %+v", e)
	}
	clk.Advance(store.MinAccountAge + time.Minute)
	send(h, p, proto.QueueJoin{Mode: "classic", TC: "5+3", Ranked: true})
	if q, _ := p.last("queue.status").(proto.QueueStatus); !q.Ranked {
		t.Fatalf("a day later, still not queued: %+v", q)
	}
}
