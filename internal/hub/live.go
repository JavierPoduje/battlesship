package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// lobbySize caps the live games list.
const lobbySize = 20

// broadcast sends presence, and the live games list if it changed, to
// every client. Run calls it every two seconds.
func (h *Hub) broadcast() {
	h.mu.Lock()
	defer h.mu.Unlock()
	envs := []proto.Envelope{proto.Encode(0, h.presenceLocked())}
	lobby := h.lobbyLocked()
	if b, _ := json.Marshal(lobby); string(b) != h.lobby {
		h.lobby = string(b)
		envs = append(envs, proto.Encode(0, lobby))
	}
	for s := range h.sessions {
		if s.Kind == "bot" {
			continue
		}
		for _, env := range envs {
			s.Send(env)
		}
	}
}

// Lobby is the live games list.
func (h *Hub) Lobby() proto.Lobby {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lobbyLocked()
}

// lobbyLocked lists the live games: the exhibition first, then rated
// games, then the most watched.
func (h *Hub) lobbyLocked() proto.Lobby {
	viewers := map[*match.Actor]int{}
	for s := range h.sessions {
		if s.actor != nil && s.seat < 0 && s.Kind != "bot" {
			viewers[s.actor]++
		}
	}
	games := []proto.LiveGame{}
	for _, a := range h.actors {
		c := a.Config()
		g := proto.LiveGame{Match: c.ID, Mode: c.Mode.String(), TC: c.TC.ID, Rated: c.Rated, Exhibition: c.Exhibition, Viewers: viewers[a]}
		for p, seat := range c.Seats {
			g.Seats[p] = proto.Seat{Label: seat.Label, Client: seat.Client, Rating: seat.Rating}
		}
		games = append(games, g)
	}
	slices.SortFunc(games, func(a, b proto.LiveGame) int {
		rank := func(g proto.LiveGame) int {
			switch {
			case g.Exhibition:
				return 0
			case g.Rated:
				return 1
			}
			return 2
		}
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(b.Viewers, a.Viewers), cmp.Compare(a.Match, b.Match))
	})
	return proto.Lobby{Games: games[:min(len(games), lobbySize)]}
}

// tickerItem is how a finished match reads in the ticker; aborts and
// draws are not news.
func tickerItem(sum match.Summary) (proto.TickerItem, bool) {
	w := sum.End.Winner
	if w < 0 || sum.End.Reason == "abort" {
		return proto.TickerItem{}, false
	}
	c := sum.Config
	item := proto.TickerItem{
		Match: c.ID, Mode: c.Mode.String(), Winner: c.Seats[w].Label, Loser: c.Seats[1-w].Label,
		Reason: sum.End.Reason, Shots: sum.Shots[w], At: sum.At.UnixMilli(),
	}
	if sum.End.Rated && c.Seats[w].Rating > 0 {
		item.Rating = c.Seats[w].Rating + sum.End.Deltas[w]
	}
	return item, true
}

// nopStore keeps nothing: for the exhibition.
type nopStore struct{}

func (nopStore) Append(context.Context, *match.State, []match.Event) error { return nil }

func (nopStore) Finish(_ context.Context, s *match.State, e match.Event) (match.End, error) {
	return *e.End, nil
}

// Finished counts the matches finished since start, by end reason; the
// exhibition is not counted.
func (h *Hub) Finished() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]int, len(h.finished))
	for k, v := range h.finished {
		out[k] = v
	}
	return out
}
