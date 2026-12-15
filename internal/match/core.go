package match

import (
	"errors"
	"math/rand/v2"
	"time"

	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// Entry is a logged event and what each viewer was told about it, computed
// when it happened. Views[0] and Views[1] are the players', Views[2] the
// spectators'.
type Entry struct {
	Event Event
	Views [3][]proto.MatchEvent
}

// Spectator is the viewer index of anyone who is not a player.
const Spectator = 2

// Core is one match's rules engine: commands and time in, events out. It
// does no I/O and reads no clock, so the same inputs always give the same
// events. Not safe for concurrent use.
type Core struct {
	S      *State
	Log    []Entry
	Online [2]bool // set by the owner; decides timeout vs abandon
	rng    *rand.Rand
}

// Command errors.
var (
	ErrOver     = errors.New("match: match is over")
	ErrNotNow   = errors.New("match: not allowed now")
	ErrHasFleet = errors.New("match: fleet already placed")
)

// New creates a match. The first event (Created) is in Log.
func New(cfg Config, now time.Time, rng *rand.Rand) *Core {
	c := &Core{S: &State{}, rng: rng}
	c.must(Event{Kind: Created, Config: &cfg}, now)
	return c
}

// Restore rebuilds a match from its stored events and appends Resumed, so
// clocks are credited for the time the server was away. The returned events
// are the new ones to persist.
func Restore(events []Event, now time.Time, rng *rand.Rand) (*Core, []Event, error) {
	c := &Core{S: &State{}, rng: rng}
	for _, e := range events {
		if _, err := c.apply(e); err != nil {
			return nil, nil, err
		}
	}
	if c.S.Phase == Over {
		return c, nil, nil
	}
	n := len(c.Log)
	c.must(Event{Kind: Resumed}, now)
	return c, c.events(n), nil
}

// events returns the events logged from index n on.
func (c *Core) events(n int) []Event {
	out := make([]Event, 0, len(c.Log)-n)
	for _, en := range c.Log[n:] {
		out = append(out, en.Event)
	}
	return out
}

func (c *Core) apply(e Event) (Entry, error) {
	if err := c.S.Apply(e); err != nil {
		return Entry{}, err
	}
	en := Entry{Event: e, Views: views(c.S, e)}
	c.Log = append(c.Log, en)
	return en, nil
}

// emit stamps and applies a new event.
func (c *Core) emit(e Event, now time.Time) error {
	e.Seq, e.At = c.S.Seq+1, now
	_, err := c.apply(e)
	return err
}

// must emits an event the core built itself; failure is a bug.
func (c *Core) must(e Event, now time.Time) {
	if err := c.emit(e, now); err != nil {
		panic("match: core built an illegal event: " + err.Error())
	}
}

// Place places player p's fleet, or a random one when l is nil.
func (c *Core) Place(now time.Time, p int, l *game.Layout) ([]Event, error) {
	n := len(c.Log)
	c.Tick(now)
	switch {
	case c.S.Phase == Over:
		return c.events(n), ErrOver
	case c.S.Phase != Placement || c.S.Suspended:
		return c.events(n), ErrNotNow
	case c.S.Placed[p]:
		return c.events(n), ErrHasFleet
	}
	if l == nil {
		c.place(now, p, true)
		return c.events(n), nil
	}
	if err := l.Validate(); err != nil {
		return c.events(n), err
	}
	var salt [32]byte
	fill(c.rng, salt[:])
	c.must(Event{Kind: Placed, Player: p, Layout: l.Encode(), Salt: salt[:]}, now)
	return c.events(n), nil
}

func (c *Core) place(now time.Time, p int, auto bool) {
	l := game.RandomLayout(c.rng)
	var salt [32]byte
	fill(c.rng, salt[:])
	c.must(Event{Kind: Placed, Player: p, Layout: l.Encode(), Salt: salt[:], Auto: auto}, now)
}

// fill draws salt bytes from the match's source. The Actor seeds that
// source from crypto/rand, so live salts are unguessable; the simulator
// seeds it from its seed, so runs replay exactly.
func fill(r *rand.Rand, b []byte) {
	for i := range b {
		b[i] = byte(r.Uint32())
	}
}

// Fire plays player p's volley.
func (c *Core) Fire(now time.Time, p int, cells []game.Cell) ([]Event, error) {
	n := len(c.Log)
	c.Tick(now)
	switch {
	case c.S.Phase == Over:
		return c.events(n), ErrOver
	case c.S.Phase != Battle || c.S.Suspended:
		return c.events(n), ErrNotNow
	}
	if err := c.emit(Event{Kind: Volley, Player: p, Cells: cells}, now); err != nil {
		return c.events(n), err
	}
	if w, over := c.S.Game.Winner(); over {
		c.finish(now, w, "sunk")
	}
	return c.events(n), nil
}

// Resign ends the match in the opponent's favour.
func (c *Core) Resign(now time.Time, p int) ([]Event, error) {
	n := len(c.Log)
	c.Tick(now)
	if c.S.Phase == Over {
		return c.events(n), ErrOver
	}
	if c.S.Phase == Placement {
		c.finish(now, -1, "abort") // nothing was played: nobody wins
	} else {
		c.finish(now, 1-p, "resign")
	}
	return c.events(n), nil
}

// Suspend freezes the clocks before the server goes down.
func (c *Core) Suspend(now time.Time) []Event {
	n := len(c.Log)
	if c.S.Phase != Over && !c.S.Suspended {
		c.must(Event{Kind: Suspended}, now)
	}
	return c.events(n)
}

// Deadline is when Tick next has something to do.
func (c *Core) Deadline() (time.Time, bool) {
	s := c.S
	if s.Suspended {
		return time.Time{}, false
	}
	switch s.Phase {
	case Placement:
		return s.PlaceBy, true
	case Battle:
		t := s.Game.Turn()
		d, _ := s.Bank.FlagIn(s.LastAt)
		at := s.LastAt.Add(d)
		if !s.Fired[t] {
			at = minTime(at, s.TurnAt.Add(AbortAfter))
		}
		return at, true
	}
	return time.Time{}, false
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// Tick applies whatever time has decided by now: auto-placement, aborts,
// flag falls. Every command calls it first, so a late command can never
// beat a flag that has already fallen.
func (c *Core) Tick(now time.Time) []Event {
	n := len(c.Log)
	s := c.S
	if s.Suspended {
		return nil
	}
	if s.Phase == Placement && !now.Before(s.PlaceBy) {
		for p := range 2 {
			if !s.Placed[p] {
				c.place(s.PlaceBy, p, true)
			}
		}
	}
	if s.Phase == Battle {
		t := s.Game.Turn()
		abortAt := s.TurnAt.Add(AbortAfter)
		d, _ := s.Bank.FlagIn(s.LastAt)
		flagAt := s.LastAt.Add(d)
		switch {
		case !s.Fired[t] && !now.Before(abortAt) && !abortAt.After(flagAt):
			c.finish(abortAt, -1, "abort")
		case !now.Before(flagAt):
			reason := "timeout"
			if !c.Online[t] {
				reason = "abandon"
			}
			c.finish(flagAt, 1-t, reason)
		}
	}
	return c.events(n)
}

// finish ends the match. Whether it counts for rating follows plan §4.1:
// aborts never do; a game decided by time or resignation needs at least two
// shots from each side, and a flag win needs at least one hit.
func (c *Core) finish(now time.Time, winner int, reason string) {
	s := c.S
	rated := s.Config.Rated && reason != "abort"
	if rated && reason != "sunk" {
		rated = s.Game != nil && s.Game.Shots(0) >= 2 && s.Game.Shots(1) >= 2
		if reason != "resign" && rated {
			rated = hits(s.Shots[winner]) > 0
		}
	}
	c.must(Event{Kind: Finished, End: &End{Winner: winner, Reason: reason, Rated: rated}}, now)
}

func hits(shots []game.Shot) int {
	n := 0
	for _, s := range shots {
		if s.Result != game.Miss {
			n++
		}
	}
	return n
}

// SetEnd records what the store decided for the finished match (rated or
// not, and the rating changes), in the state and in the last log entry's
// views.
func (c *Core) SetEnd(stored End) {
	if c.S.End == nil {
		return
	}
	c.S.End.Rated, c.S.End.Deltas = stored.Rated, stored.Deltas
	last := &c.Log[len(c.Log)-1]
	if last.Event.Kind == Finished {
		end := *last.Event.End
		end.Rated, end.Deltas = stored.Rated, stored.Deltas
		last.Event.End = &end
		last.Views = views(c.S, last.Event)
	}
}

// Since returns what viewer v needs to catch up from lastSeq, or ok=false
// if the gap is too big and a snapshot is better.
func (c *Core) Since(v int, lastSeq int64) (out []proto.MatchEvent, seqs []int64, ok bool) {
	const maxReplay = 200
	if lastSeq < 0 || lastSeq > c.S.Seq || c.S.Seq-lastSeq > maxReplay {
		return nil, nil, false
	}
	for _, en := range c.Log[lastSeq:] {
		for _, m := range en.Views[v] {
			out = append(out, m)
			seqs = append(seqs, en.Event.Seq)
		}
	}
	return out, seqs, true
}
