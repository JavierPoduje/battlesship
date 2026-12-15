package match

import (
	"errors"

	"github.com/JavierPoduje/battlesship/internal/proto"
)

// ErrLive is returned for a replay of a game still being played: its
// fleets are secret until it ends.
var ErrLive = errors.New("match: game not finished")

// Replay folds a finished match's events into its public record, both
// fleets revealed. A live match is refused: the replay shows everything.
func Replay(events []Event) (proto.Replay, error) {
	s := &State{}
	var vs []proto.ReplayVolley
	var started int64
	for _, e := range events {
		before := 0
		if e.Kind == Volley && e.Player >= 0 && e.Player < 2 {
			before = len(s.Shots[e.Player])
		}
		if err := s.Apply(e); err != nil {
			return proto.Replay{}, err
		}
		switch {
		case e.Kind == Volley:
			v := proto.ReplayVolley{Player: e.Player, At: e.At.UnixMilli()}
			for _, sh := range s.Shots[e.Player][before:] {
				v.Shots = append(v.Shots, wireShot(sh))
			}
			vs = append(vs, v)
		case e.Kind == Placed && s.Phase == Battle:
			started = e.At.UnixMilli()
		}
	}
	if s.Phase != Over {
		return proto.Replay{}, ErrLive
	}
	snap := Snapshot(s, Spectator, s.LastAt)
	if started == 0 && len(events) > 0 {
		started = events[0].At.UnixMilli()
	}
	return proto.Replay{
		Match: s.Config.ID, Mode: snap.Mode, TC: snap.TC, Rated: s.End.Rated, Seats: snap.Seats,
		Started: started, Result: *snap.Result, Volleys: vs,
	}, nil
}
