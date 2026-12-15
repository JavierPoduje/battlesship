// Package match runs one battle. Its state is always a fold over its
// events (State.Apply), so live play, replays, reconnects and crash recovery
// are the same code. Core is the synchronous rules engine (deterministic,
// driven by the simulator); Actor wraps it in a goroutine with timers,
// persistence and clients. Hidden ships leave this package only through the
// per-viewer views built in view.go.
package match

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
)

// Timing rules (plan §4.1).
const (
	PlacementTime = 60 * time.Second // simultaneous placement, then auto-place
	AbortAfter    = 30 * time.Second // a player who never fires in their first turn aborts the game
)

// Seat is one side of a match.
type Seat struct {
	Player string `json:"player"` // account id, "guest:…" or "bot:<name>"
	Label  string `json:"label"`
	Client string `json:"client"` // ssh | web | bot
	Rating int    `json:"rating,omitempty"`
}

// Config is fixed when the match is created.
type Config struct {
	ID    string            `json:"id"`
	Mode  game.Mode         `json:"mode"`
	TC    clock.TimeControl `json:"tc"`
	Rated bool              `json:"rated"`
	Seats [2]Seat           `json:"seats"`
	// Exhibition is the endless bot-vs-bot game on the home page: never
	// stored, counted or put in the ticker.
	Exhibition bool `json:"exhibition,omitempty"`
}

// Kind is an event type.
type Kind string

// Event kinds. Only these are persisted; presence and controller changes
// are connection state, not match state.
const (
	Created   Kind = "created"
	Placed    Kind = "placed"
	Volley    Kind = "volley"
	Suspended Kind = "suspended"
	Resumed   Kind = "resumed"
	Finished  Kind = "finished"
)

// Event is one persisted fact. It carries hidden data (layouts, salts) and
// is never sent to a client as is.
type Event struct {
	Seq    int64       `json:"seq"`
	At     time.Time   `json:"at"`
	Kind   Kind        `json:"kind"`
	Player int         `json:"player,omitempty"`
	Config *Config     `json:"config,omitempty"` // created
	Layout []byte      `json:"layout,omitempty"` // placed: game.Layout.Encode()
	Salt   []byte      `json:"salt,omitempty"`   // placed
	Auto   bool        `json:"auto,omitempty"`   // placed by the server
	Cells  []game.Cell `json:"cells,omitempty"`  // volley
	End    *End        `json:"end,omitempty"`    // finished
}

// End is how a match finished.
type End struct {
	Winner int    `json:"winner"` // -1 for an abort
	Reason string `json:"reason"` // sunk | resign | timeout | abandon | abort
	Rated  bool   `json:"rated"`
	Deltas [2]int `json:"deltas"`
}

// Phase is where a match is in its life.
type Phase uint8

// Phases.
const (
	Placement Phase = iota
	Battle
	Over
)

func (p Phase) String() string { return [...]string{"placement", "battle", "finished"}[p] }

// State is the fold of a match's events.
type State struct {
	Config    Config
	Phase     Phase
	Seq       int64
	LastAt    time.Time
	PlaceBy   time.Time // placement deadline
	Placed    [2]bool
	Layouts   [2]game.Layout
	Salts     [2][32]byte
	Game      *game.Game
	Bank      *clock.Bank
	TurnAt    time.Time // when the current turn began (for the abort rule)
	Fired     [2]bool
	Shots     [2][]game.Shot // Shots[p]: every shot player p fired, in order
	Suspended bool
	pausedAt  time.Time
	End       *End
}

// Errors Apply returns for an event that cannot follow the state.
var (
	ErrSeq     = errors.New("match: event out of sequence")
	ErrPhase   = errors.New("match: event not allowed in this phase")
	ErrPlayer  = errors.New("match: bad player")
	ErrFlagged = errors.New("match: player's flag has fallen")
)

// Apply folds one event into the state. It changes nothing when it fails.
func (s *State) Apply(e Event) error {
	if e.Seq != s.Seq+1 {
		return fmt.Errorf("%w: %d after %d", ErrSeq, e.Seq, s.Seq)
	}
	if (e.Kind != Created && s.Seq == 0) || (s.Phase == Over && s.Seq > 0) {
		return ErrPhase
	}
	if e.Player != 0 && e.Player != 1 {
		return ErrPlayer
	}
	switch e.Kind {
	case Created:
		if s.Seq != 0 || e.Config == nil {
			return ErrPhase
		}
		s.Config = *e.Config
		s.Phase = Placement
		s.PlaceBy = e.At.Add(PlacementTime)
	case Placed:
		if s.Phase != Placement || s.Suspended || s.Placed[e.Player] || len(e.Salt) != 32 {
			return ErrPhase
		}
		l, err := game.DecodeLayout(e.Layout)
		if err != nil {
			return err
		}
		other := s.Layouts[1-e.Player]
		if s.Placed[1-e.Player] {
			g, err := game.NewGame(s.Config.Mode, pick(e.Player, l, other), pick(1-e.Player, l, other))
			if err != nil {
				return err
			}
			s.Game, s.Bank = g, clock.NewBank(s.Config.TC)
			s.Bank.Start(0, e.At)
			s.Phase, s.TurnAt = Battle, e.At
		}
		s.Placed[e.Player], s.Layouts[e.Player] = true, l
		copy(s.Salts[e.Player][:], e.Salt)
	case Volley:
		if s.Phase != Battle || s.Suspended {
			return ErrPhase
		}
		if e.Player == s.Game.Turn() && s.Bank.Left(e.Player, e.At) <= 0 {
			return ErrFlagged
		}
		shots, err := s.Game.Fire(e.Player, e.Cells)
		if err != nil {
			return err
		}
		if _, over := s.Game.Winner(); over {
			s.Bank.Stop(e.At)
		} else {
			s.Bank.Moved(e.At)
		}
		s.Shots[e.Player] = append(s.Shots[e.Player], shots...)
		s.Fired[e.Player], s.TurnAt = true, e.At
	case Suspended:
		if s.Suspended {
			return ErrPhase
		}
		if s.Bank != nil {
			s.Bank.Stop(e.At)
		}
		s.Suspended, s.pausedAt = true, e.At
	case Resumed:
		// After a crash there was no Suspended: freeze from the last thing
		// we know happened. Either way the downtime is credited to everyone.
		from := s.pausedAt
		if !s.Suspended {
			from = s.LastAt
			if s.Bank != nil {
				s.Bank.Stop(from)
			}
		}
		down := e.At.Sub(from)
		s.PlaceBy, s.TurnAt = s.PlaceBy.Add(down), s.TurnAt.Add(down)
		if s.Phase == Battle {
			s.Bank.Start(s.Game.Turn(), e.At)
		}
		s.Suspended = false
	case Finished:
		if e.End == nil {
			return ErrPhase
		}
		if s.Bank != nil {
			s.Bank.Stop(e.At)
		}
		end := *e.End
		s.End, s.Phase = &end, Over
	default:
		return fmt.Errorf("match: unknown event kind %q", e.Kind)
	}
	s.Seq, s.LastAt = e.Seq, e.At
	return nil
}

// pick orders two layouts by player.
func pick(p int, mine, theirs game.Layout) game.Layout {
	if p == 0 {
		return mine
	}
	return theirs
}

// Hash is a digest of everything the state means. Folding the same events
// must always give the same hash (the simulator's determinism check).
func (s *State) Hash() [32]byte {
	type board struct {
		Left  int64
		Shots []game.Shot
	}
	sum := struct {
		Config    Config
		Phase     Phase
		Seq       int64
		PlaceBy   time.Time
		Placed    [2]bool
		Layouts   [2]game.Layout
		Salts     [2][32]byte
		TurnAt    time.Time
		Fired     [2]bool
		Boards    [2]board
		Suspended bool
		End       *End
	}{s.Config, s.Phase, s.Seq, s.PlaceBy, s.Placed, s.Layouts, s.Salts, s.TurnAt, s.Fired, [2]board{}, s.Suspended, s.End}
	for p := range 2 {
		sum.Boards[p].Shots = s.Shots[p]
		if s.Bank != nil {
			sum.Boards[p].Left = int64(s.Bank.Left(p, s.LastAt))
		}
	}
	b, err := json.Marshal(sum)
	if err != nil {
		panic(err)
	}
	return sha256.Sum256(b)
}

// Fold rebuilds a state from its events.
func Fold(events []Event) (*State, error) {
	s := &State{}
	for _, e := range events {
		if err := s.Apply(e); err != nil {
			return nil, fmt.Errorf("event %d (%s): %w", e.Seq, e.Kind, err)
		}
	}
	return s, nil
}
