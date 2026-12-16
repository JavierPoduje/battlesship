package hub

import (
	"context"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

func (p *player) all(t string) []proto.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []proto.Message
	for _, e := range p.msgs {
		if e.T == t {
			m, _ := proto.Decode(e)
			out = append(out, m)
		}
	}
	return out
}

func TestExhibition(t *testing.T) {
	clk, st := clock.NewFake(t0), store.NewMemory()
	h := New(Options{Clock: clk, Store: st, Exhibition: true})
	h.Tick()
	lobby := h.Lobby()
	if len(lobby.Games) != 1 || !lobby.Games[0].Exhibition || lobby.Games[0].Seats[0].Label != "kraken" {
		t.Fatalf("lobby %+v", lobby)
	}
	if pr := h.Presence(); pr.AtSea != 0 {
		t.Fatalf("the exhibition counted as a battle: %+v", pr)
	}
	id := lobby.Games[0].Match

	// A spectator sees it labelled, with Kraken's heatmap once it is under way.
	fan := join(h, clk, proto.Identity{ID: "guest:f", Label: "f", Guest: true}, "web", false)
	send(h, fan, proto.Spectate{Match: id})
	settle(h)
	if snap, _ := fan.last("match.snapshot").(proto.MatchSnapshot); !snap.Exhibition {
		t.Fatalf("spectator snapshot not labelled: %+v", snap)
	}
	heated := func() bool {
		for _, m := range fan.all("match.event") {
			if len(m.(proto.MatchEvent).Heat) == 100 {
				return true
			}
		}
		return false
	}
	for i := 0; !heated(); i++ {
		if i > 5000 {
			t.Fatal("no heat on the exhibition's volleys")
		}
		clk.Advance(100 * time.Millisecond)
		settle(h)
	}
	if h.Lobby().Games[0].Viewers != 1 {
		t.Fatal("the spectator is not counted")
	}
	send(h, fan, proto.Spectate{}) // stop watching
	settle(h)
	if h.Lobby().Games[0].Viewers != 0 {
		t.Fatal("still watching after spectate \"\"")
	}

	run(t, h, clk) // the exhibition ends...
	if evs, _ := st.Events(context.Background(), id); len(evs) != 0 {
		t.Fatalf("the exhibition was stored: %d events", len(evs))
	}
	if items := fan.all("ticker"); len(items) != 1 || len(items[0].(proto.Ticker).Items) != 0 {
		t.Fatalf("the exhibition reached the ticker: %+v", items)
	}
	h.Tick()
	if len(h.Lobby().Games) != 0 {
		t.Fatal("restarted without a pause")
	}
	clk.Advance(ExhibitionPause)
	h.Tick() // ...and another begins
	if g := h.Lobby().Games; len(g) != 1 || g[0].Match == id {
		t.Fatalf("no new exhibition: %+v", g)
	}
}

func TestTickerAndEmotes(t *testing.T) {
	clk, st := clock.NewFake(t0), store.NewMemory()
	h := newHub(t, st, clk)
	a := join(h, clk, proto.Identity{ID: "guest:a", Label: "anna", Guest: true}, "web", false)
	b := join(h, clk, proto.Identity{ID: "guest:b", Label: "ben", Guest: true}, "ssh", false)
	watcher := join(h, clk, proto.Identity{ID: "guest:w", Label: "w", Guest: true}, "web", false)
	send(h, a, proto.RoomCreate{Mode: "classic", TC: "2+1"})
	code := a.last("room.status").(proto.RoomStatus).Code
	send(h, b, proto.RoomJoin{Code: code})
	settle(h)
	id := a.last("match.snapshot").(proto.MatchSnapshot).Match
	send(h, watcher, proto.Spectate{Match: id})

	send(h, a, proto.Emote{Emote: "glhf"})
	send(h, a, proto.Emote{Emote: "gg"}) // too soon: dropped
	send(h, a, proto.Emote{Emote: "<script>"})
	settle(h)
	if e, _ := a.last("error").(proto.Error); e.Code != "invalid" {
		t.Fatalf("unknown emote: %+v", e)
	}
	for _, p := range []*player{b, watcher} {
		var got []string
		for _, m := range p.all("match.event") {
			if e := m.(proto.MatchEvent); e.Kind == "emote" {
				got = append(got, e.Emote)
			}
		}
		if len(got) != 1 || got[0] != "glhf" {
			t.Fatalf("emotes seen: %v", got)
		}
	}
	send(h, watcher, proto.Emote{Emote: "wow"}) // spectators cannot
	settle(h)
	if e, _ := watcher.last("error").(proto.Error); e.Code != "no_match" {
		t.Fatalf("spectator emote: %+v", e)
	}

	// Both place, then ben resigns: the ticker says so, to everyone.
	send(h, a, proto.PlaceSubmit{})
	send(h, b, proto.PlaceSubmit{})
	settle(h)
	send(h, a, proto.Fire{Cells: []string{"A1"}})
	settle(h)
	send(h, b, proto.Fire{Cells: []string{"A1"}})
	settle(h)
	send(h, b, proto.Resign{})
	run(t, h, clk)
	h.broadcast() // results go out with the next broadcast, batched
	h.broadcast() // and only once
	var items []proto.TickerItem
	for _, m := range watcher.all("ticker") {
		items = append(items, m.(proto.Ticker).Items...)
	}
	if len(items) != 1 || items[0].Winner != "anna" || items[0].Loser != "ben" || items[0].Reason != "resign" || items[0].Shots > 1 {
		t.Fatalf("ticker %+v", items)
	}
	late := join(h, clk, proto.Identity{ID: "guest:l", Label: "l", Guest: true}, "web", false)
	if tk, _ := late.last("ticker").(proto.Ticker); len(tk.Items) != 1 || tk.Items[0].Match != id {
		t.Fatalf("a new client's ticker: %+v", tk)
	}
	if late.last("lobby.games") == nil || late.last("presence") == nil {
		t.Fatal("a new client gets the lobby and presence at once")
	}
}

var _ match.Store = nopStore{}
