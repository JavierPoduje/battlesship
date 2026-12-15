package match

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"regexp"
	"time"

	"github.com/JavierPoduje/battlesship/internal/bot"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// views is the redaction choke point for events: what each viewer is told
// about e, given the state just after it. Only a player's own clients ever
// get their layout before the end; the opponent's ships appear only as hit
// cells, as sunk ships, and in the final reveal.
func views(s *State, e Event) [3][]proto.MatchEvent {
	base := proto.MatchEvent{Match: s.Config.ID, At: e.At.UnixMilli(), Player: e.Player}
	var out [3][]proto.MatchEvent
	all := func(m proto.MatchEvent) {
		for v := range out {
			out[v] = append(out[v], m)
		}
	}
	switch e.Kind {
	case Placed:
		m := base
		m.Kind = "placed"
		for v := range out {
			mv := m
			if v == e.Player {
				mv.Layout = proto.FromLayout(s.Layouts[e.Player])
			}
			out[v] = append(out[v], mv)
		}
		if s.Phase == Battle {
			m := base
			m.Kind, m.Player = "battle_started", 0
			commits := commits(s)
			m.Commits = &commits
			turnInfo(s, &m, e.At)
			all(m)
		}
	case Volley:
		m := base
		m.Kind = "volley"
		fired := s.Shots[e.Player]
		for _, sh := range fired[len(fired)-len(e.Cells):] {
			m.Shots = append(m.Shots, wireShot(sh))
		}
		turnInfo(s, &m, e.At)
		all(m)
		if h := heat(s); h != nil {
			out[Spectator][len(out[Spectator])-1].Heat = h
		}
	case Suspended, Resumed:
		m := base
		m.Kind = string(e.Kind)
		m.Clock = clockAt(s, e.At)
		all(m)
	case Finished:
		m := base
		m.Kind = "finished"
		m.Result = result(s)
		m.Clock = clockAt(s, e.At)
		all(m)
	}
	return out
}

var krakenID = "bot:" + bot.Kraken{}.Name()

// heat is Kraken's density over the board it attacks, scaled 0–99 over the
// cells not yet fired at, or nil if Kraken is not playing. It comes from
// the public board only, like Kraken's own shots.
func heat(s *State) []int {
	if s.Phase != Battle || s.Game == nil {
		return nil
	}
	for k, seat := range s.Config.Seats {
		if seat.Player != krakenID {
			continue
		}
		v := s.Game.Board(1 - k).View()
		d := bot.Density(&v)
		top := 0.0
		for c, x := range d {
			if v.Marks[c] == game.Unknown {
				top = max(top, x)
			}
		}
		out := make([]int, game.Cells)
		for c, x := range d {
			if v.Marks[c] == game.Unknown && top > 0 {
				out[c] = int(99 * x / top)
			}
		}
		return out
	}
	return nil
}

func turnInfo(s *State, m *proto.MatchEvent, at time.Time) {
	if s.Game == nil {
		return
	}
	m.Turn, m.Volley = s.Game.Turn(), s.Game.Volley()
	m.Clock = clockAt(s, at)
}

func wireShot(sh game.Shot) proto.Shot {
	w := proto.Shot{Cell: sh.Cell.String(), Result: [...]string{"miss", "hit", "sunk"}[sh.Result]}
	if sh.Result == game.Sunk {
		ship := proto.FromShip(sh.Ship)
		w.Sunk = &ship
	}
	return w
}

func commits(s *State) [2]string {
	var c [2]string
	for p := range 2 {
		h := game.Commit(s.Layouts[p], s.Salts[p])
		c[p] = hex.EncodeToString(h[:])
	}
	return c
}

func clockAt(s *State, at time.Time) *proto.Clock {
	c := &proto.Clock{Running: -1, ServerNow: at.UnixMilli()}
	if s.Bank == nil {
		base := s.Config.TC.Base.Milliseconds()
		c.Left = [2]int64{base, base}
		return c
	}
	for p := range 2 {
		c.Left[p] = s.Bank.Left(p, at).Milliseconds()
	}
	c.Running = s.Bank.Running()
	return c
}

func result(s *State) *proto.Result {
	if s.End == nil {
		return nil
	}
	r := &proto.Result{Winner: s.End.Winner, Reason: s.End.Reason, Rated: s.End.Rated, Deltas: s.End.Deltas}
	for p := range 2 {
		if s.Placed[p] {
			r.Reveal[p] = proto.Reveal{Layout: proto.FromLayout(s.Layouts[p]), Salt: hex.EncodeToString(s.Salts[p][:])}
		}
	}
	return r
}

// Snapshot is the whole match as viewer v (0, 1 or Spectator) may see it.
func Snapshot(s *State, v int, now time.Time) proto.MatchSnapshot {
	snap := proto.MatchSnapshot{
		Match: s.Config.ID, Seq: s.Seq, Mode: s.Config.Mode.String(), TC: s.Config.TC.ID,
		Rated: s.Config.Rated, You: v, Phase: s.Phase.String(), Placed: s.Placed, Turn: -1,
		Clock: *clockAt(s, now), Result: result(s),
	}
	if v == Spectator {
		snap.You = -1
	}
	for p, seat := range s.Config.Seats {
		snap.Seats[p] = proto.Seat{Label: seat.Label, Client: seat.Client, Rating: seat.Rating}
	}
	if v < Spectator && s.Placed[v] {
		snap.Own = proto.FromLayout(s.Layouts[v])
	}
	for p := range 2 {
		b := proto.Board{Shots: []proto.Shot{}, Sunk: []proto.Ship{}}
		for _, sh := range s.Shots[1-p] {
			b.Shots = append(b.Shots, wireShot(sh))
		}
		if s.Game != nil {
			for _, ship := range s.Game.Board(p).View().Sunk {
				b.Sunk = append(b.Sunk, proto.FromShip(ship))
			}
		}
		snap.Boards[p] = b
	}
	snap.Exhibition = s.Config.Exhibition
	if v == Spectator {
		snap.Heat = heat(s)
	}
	switch s.Phase {
	case Placement:
		snap.PlaceBy = s.PlaceBy.UnixMilli()
	case Battle:
		snap.Turn, snap.Volley = s.Game.Turn(), s.Game.Volley()
		snap.Commits = commits(s)
	case Over:
		if s.Game != nil {
			snap.Commits = commits(s)
		}
	}
	return snap
}

var (
	shipRe = regexp.MustCompile(`\{"kind":"([a-z]+)","bow":"([A-J](?:10|[1-9]))","dir":"([hv])"\}`)
	cellRe = regexp.MustCompile(`"([A-J](?:10|[1-9]))"`)
	bowKey = []byte(`"bow":`)
)

// LeakCheck verifies that a message about to go to viewer v reveals no
// hidden ship. While the match runs, every ship in the encoded message must
// be the viewer's own or a sunk one, and every cell must have been shot at
// or belong to the viewer's own fleet. It scans the bytes the client would
// receive, so no field can hide from it; a ship in any other shape fails.
func LeakCheck(s *State, v int, env proto.Envelope) error {
	if s.Phase == Over {
		return nil
	}
	b := env.D
	var own [game.Cells]bool
	mine := v < Spectator && s.Placed[v]
	if mine {
		for _, ship := range s.Layouts[v] {
			cells, _ := ship.Cells()
			for _, c := range cells {
				own[c] = true
			}
		}
	}
	ships := shipRe.FindAllSubmatch(b, -1)
	if n := bytes.Count(b, bowKey); n != len(ships) {
		return fmt.Errorf("%s: %d ship fields but %d ships in the known shape", env.T, n, len(ships))
	}
	for _, m := range ships {
		ship, ok := proto.ToShip(proto.Ship{Kind: string(m[1]), Bow: string(m[2]), Dir: string(m[3])})
		if !ok {
			return fmt.Errorf("%s: unparseable ship %s", env.T, m[0])
		}
		if mine && s.Layouts[v][ship.Kind] == ship {
			continue
		}
		visible := false
		for f := range 2 {
			if s.Placed[f] && s.Layouts[f][ship.Kind] == ship && s.Game != nil && sunk(s.Game.Board(f), ship) {
				visible = true
			}
		}
		if !visible {
			return fmt.Errorf("%s: hidden %v at %v sent to viewer %d", env.T, ship.Kind, ship.Bow, v)
		}
	}
	for _, m := range cellRe.FindAllSubmatch(b, -1) {
		c, _ := game.ParseCell(string(m[1]))
		shot := s.Game != nil && (s.Game.Board(0).Shot(c) || s.Game.Board(1).Shot(c))
		if !shot && !own[c] {
			return fmt.Errorf("%s: unshot cell %v sent to viewer %d", env.T, c, v)
		}
	}
	return nil
}

func sunk(b *game.Board, ship game.Ship) bool {
	cells, _ := ship.Cells()
	for _, c := range cells {
		if !b.Shot(c) {
			return false
		}
	}
	return true
}
