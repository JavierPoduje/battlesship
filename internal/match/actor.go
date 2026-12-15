package match

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// Store is where an actor persists its events.
type Store interface {
	// Append persists events in order (never Finished).
	Append(ctx context.Context, s *State, evs []Event) error
	// Finish persists the Finished event with the result and any rating
	// change in one transaction, and returns the end as stored: whether it
	// was rated (anti-farming can say no) and the rating deltas.
	Finish(ctx context.Context, s *State, e Event) (End, error)
}

// Client receives a match's messages. Send must not block.
type Client interface {
	Send(proto.Envelope)
}

// Options configure an actor.
type Options struct {
	Clock   clock.Clock
	Store   Store
	Logger  *slog.Logger
	Pending []Event       // events already in the core but not yet stored
	OnEnd   func(Summary) // called once, on its own goroutine, when the match ends
}

// Summary is a finished match, for the results ticker.
type Summary struct {
	Config Config
	End    End
	Shots  [2]int
	At     time.Time
}

// Actor runs one match on its own goroutine: commands go through an inbox,
// so the core never needs a lock. Events are stored before any client
// sees them.
type Actor struct {
	core       *Core
	opt        Options
	inbox      chan func()
	done       chan struct{}
	timer      clock.Timer
	viewers    map[Client]int // 0, 1 or Spectator
	controller [2]Client
	emoted     [2]time.Time
	ended      bool
}

// Start runs a match: a new one from New (its Created event pending) or a
// restored one from Restore (its Resumed event pending).
func Start(c *Core, opt Options) *Actor {
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	a := &Actor{core: c, opt: opt, inbox: make(chan func(), 64), done: make(chan struct{}), viewers: map[Client]int{}}
	go a.loop()
	a.post(func() { a.commit(opt.Pending) })
	return a
}

// ID is the match id.
func (a *Actor) ID() string { return a.core.S.Config.ID }

// Config is the match's fixed configuration.
func (a *Actor) Config() Config { return a.core.S.Config }

func (a *Actor) loop() {
	for {
		select {
		case f := <-a.inbox:
			f()
			if a.ended {
				close(a.done)
				return
			}
			a.schedule()
		case <-a.done:
			return
		}
	}
}

// post runs f on the actor's goroutine. After the match has ended it is
// dropped.
func (a *Actor) post(f func()) {
	select {
	case a.inbox <- f:
	case <-a.done:
	}
}

// Sync waits until everything posted before it has run (or the actor has
// stopped).
func (a *Actor) Sync() {
	ch := make(chan struct{})
	a.post(func() { close(ch) })
	select {
	case <-ch:
	case <-a.done:
	}
}

// Done is closed when the actor has stopped.
func (a *Actor) Done() <-chan struct{} { return a.done }

func (a *Actor) now() time.Time { return a.opt.Clock.Now() }

func (a *Actor) schedule() {
	if a.timer != nil {
		a.timer.Stop()
		a.timer = nil
	}
	at, ok := a.core.Deadline()
	if !ok {
		return
	}
	a.timer = a.opt.Clock.AfterFunc(max(at.Sub(a.now()), 0), func() {
		a.post(func() { a.commit(a.core.Tick(a.now())) })
	})
}

// commit stores new events, then tells every viewer what they may see.
func (a *Actor) commit(evs []Event) {
	if len(evs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rest := evs
	finished := evs[len(evs)-1].Kind == Finished
	if finished {
		rest = evs[:len(evs)-1]
	}
	if len(rest) > 0 {
		if err := a.opt.Store.Append(ctx, a.core.S, rest); err != nil {
			// The game goes on in memory; losing the record is better than
			// freezing a live game. Phase 8 adds retries.
			a.opt.Logger.Error("store events", "match", a.ID(), "err", err)
		}
	}
	if finished {
		end, err := a.opt.Store.Finish(ctx, a.core.S, evs[len(evs)-1])
		if err != nil {
			a.opt.Logger.Error("store finish", "match", a.ID(), "err", err) // shown unrated: nothing was saved
		}
		a.core.SetEnd(end)
	}
	for _, en := range a.core.Log[len(a.core.Log)-len(evs):] {
		for c, v := range a.viewers {
			for _, m := range en.Views[v] {
				c.Send(proto.Encode(en.Event.Seq, m))
			}
		}
	}
	if finished {
		a.ended = true
		if a.timer != nil {
			a.timer.Stop()
		}
		if a.opt.OnEnd != nil {
			s := a.core.S
			sum := Summary{Config: s.Config, End: *s.End, Shots: [2]int{len(s.Shots[0]), len(s.Shots[1])}, At: s.LastAt}
			go a.opt.OnEnd(sum) // never call out while holding the match
		}
	}
}

// Attach connects a client as player seat (0 or 1) or as a spectator
// (Spectator). A player's newest client takes control; the others become
// read-only. With lastSeq >= 0 the client gets the events it missed,
// otherwise (or if too many) a snapshot.
func (a *Actor) Attach(c Client, seat int, lastSeq int64) {
	a.post(func() {
		a.viewers[c] = seat
		if replay, seqs, ok := a.core.Since(seat, lastSeq); ok && lastSeq >= 0 {
			for i, m := range replay {
				c.Send(proto.Encode(seqs[i], m))
			}
		} else {
			a.sendSnapshot(c, seat)
		}
		if seat == Spectator {
			return
		}
		if old := a.controller[seat]; old != nil && old != c {
			a.sendControl(old, false)
		}
		a.controller[seat] = c
		a.sendControl(c, true)
		a.setOnline(seat, true)
	})
}

func (a *Actor) sendSnapshot(c Client, v int) {
	snap := Snapshot(a.core.S, v, a.now())
	snap.Controller = v < Spectator && a.controller[v] == c
	snap.Online = a.core.Online
	snap.Viewers = a.spectators()
	c.Send(proto.Encode(0, snap))
}

func (a *Actor) spectators() int {
	n := 0
	for _, v := range a.viewers {
		if v == Spectator {
			n++
		}
	}
	return n
}

func (a *Actor) sendControl(c Client, on bool) {
	c.Send(proto.Encode(0, proto.MatchEvent{Match: a.ID(), Kind: "controller", At: a.now().UnixMilli(), Controller: &on}))
}

func (a *Actor) setOnline(seat int, on bool) {
	if a.core.Online[seat] == on {
		return
	}
	a.core.Online[seat] = on
	online := a.core.Online
	m := proto.MatchEvent{Match: a.ID(), Kind: "presence", At: a.now().UnixMilli(), Player: seat, Online: &online}
	for c := range a.viewers {
		c.Send(proto.Encode(0, m))
	}
}

// Detach disconnects a client. If it controlled its seat, the seat's next
// client takes over; if there is none, the player is offline (their clock
// keeps running).
func (a *Actor) Detach(c Client) {
	a.post(func() {
		seat, ok := a.viewers[c]
		if !ok {
			return
		}
		delete(a.viewers, c)
		if seat == Spectator || a.controller[seat] != c {
			return
		}
		a.controller[seat] = nil
		for other, v := range a.viewers {
			if v == seat {
				a.controller[seat] = other
				a.sendControl(other, true)
				return
			}
		}
		a.setOnline(seat, false)
	})
}

// ErrNotController is returned to a read-only client that tries to play.
var ErrNotController = errors.New("match: this client is not in control")

// seatOf returns the seat c controls.
func (a *Actor) seatOf(c Client) (int, error) {
	for p, ctl := range a.controller {
		if ctl == c {
			return p, nil
		}
	}
	return 0, ErrNotController
}

func (a *Actor) do(c Client, ref string, f func(now time.Time, p int) ([]Event, error)) {
	a.post(func() {
		p, err := a.seatOf(c)
		if err == nil {
			var evs []Event
			evs, err = f(a.now(), p)
			a.commit(evs)
		}
		if err != nil {
			c.Send(proto.Encode(0, proto.Error{Code: code(err), Message: err.Error(), Ref: ref}))
		}
	})
}

// Place places c's fleet (nil: auto).
func (a *Actor) Place(c Client, l *game.Layout) {
	a.do(c, proto.PlaceSubmit{}.Type(), func(now time.Time, p int) ([]Event, error) { return a.core.Place(now, p, l) })
}

// Fire fires c's volley.
func (a *Actor) Fire(c Client, cells []game.Cell) {
	a.do(c, proto.Fire{}.Type(), func(now time.Time, p int) ([]Event, error) { return a.core.Fire(now, p, cells) })
}

// Resign resigns c's seat.
func (a *Actor) Resign(c Client) {
	a.do(c, proto.Resign{}.Type(), func(now time.Time, p int) ([]Event, error) { return a.core.Resign(now, p) })
}

// EmoteGap is how often a player may send an emote.
const EmoteGap = 2 * time.Second

// Emote shows c's player's quick message to everyone in the match. It is
// not stored: like presence, it is not match state.
func (a *Actor) Emote(c Client, e string) {
	a.post(func() {
		p, err := a.seatOf(c)
		now := a.now()
		if err != nil || a.ended || now.Sub(a.emoted[p]) < EmoteGap {
			return
		}
		a.emoted[p] = now
		m := proto.MatchEvent{Match: a.ID(), Kind: "emote", At: now.UnixMilli(), Player: p, Emote: e}
		for v := range a.viewers {
			v.Send(proto.Encode(0, m))
		}
	})
}

// Suspend freezes the clocks and stores that, then stops the actor. Used on
// graceful shutdown; the match continues after Restore.
func (a *Actor) Suspend() {
	a.post(func() {
		a.commit(a.core.Suspend(a.now()))
		if !a.ended {
			a.ended = true
			if a.timer != nil {
				a.timer.Stop()
			}
		}
	})
	<-a.done
}

// code maps an error to a stable code clients can switch on.
func code(err error) string {
	switch {
	case errors.Is(err, ErrNotController):
		return "not_controller"
	case errors.Is(err, ErrOver):
		return "match_over"
	case errors.Is(err, game.ErrNotYourTurn):
		return "not_your_turn"
	case errors.Is(err, game.ErrAlreadyShot), errors.Is(err, game.ErrDuplicate):
		return "already_shot"
	case errors.Is(err, game.ErrShotCount):
		return "wrong_volley"
	case errors.Is(err, ErrHasFleet):
		return "already_placed"
	case errors.Is(err, ErrNotNow):
		return "not_now"
	}
	return "invalid"
}
