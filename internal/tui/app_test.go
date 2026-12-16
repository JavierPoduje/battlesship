package tui

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// fixture builds a real match with the engine and plays it to a point.
type fixture struct {
	c   *match.Core
	r   *rand.Rand
	now time.Time
}

func newFixture(mode game.Mode, rated bool) *fixture {
	r := rand.New(rand.NewPCG(42, 42))
	cfg := match.Config{ID: "7kq2mxra", Mode: mode, TC: clock.Blitz, Rated: rated, Seats: [2]match.Seat{
		{Player: "a", Label: "kestrel", Client: "ssh", Rating: 1612}, {Player: "b", Label: "vexer", Client: "web", Rating: 1587},
	}}
	return &fixture{c: match.New(cfg, t0, r), r: r, now: t0}
}

func (f *fixture) place() *fixture {
	_, _ = f.c.Place(f.now, 0, nil)
	_, _ = f.c.Place(f.now, 1, nil)
	return f
}

// shots plays n volleys of random legal fire.
func (f *fixture) shots(n int) *fixture {
	for range n {
		if f.c.S.Phase != match.Battle {
			return f
		}
		f.now = f.now.Add(time.Second) // the increment refunds it: nobody flags
		p := f.c.S.Game.Turn()
		var cells []game.Cell
		for _, i := range f.r.Perm(game.Cells) {
			if !f.c.S.Game.Board(1 - p).Shot(game.Cell(i)) {
				cells = append(cells, game.Cell(i))
			}
		}
		_, _ = f.c.Fire(f.now, p, cells[:f.c.S.Game.Volley()])
	}
	return f
}

func (f *fixture) snapshot(viewer int) proto.MatchSnapshot {
	s := match.Snapshot(f.c.S, viewer, f.now)
	s.Controller = viewer < match.Spectator
	s.Online = [2]bool{true, true}
	return s
}

type sent struct{ msgs []proto.Message }

func (s *sent) send(m proto.Message) { s.msgs = append(s.msgs, m) }

func (s *sent) last() proto.Message {
	if len(s.msgs) == 0 {
		return nil
	}
	return s.msgs[len(s.msgs)-1]
}

func app(guest bool, out *sent, now time.Time) *App {
	id := proto.Identity{ID: "a", Label: "kestrel"}
	if guest {
		id = proto.Identity{ID: "guest:x", Label: "guest-4821", Guest: true}
	}
	a := New(Options{
		Identity: id, Fingerprint: "SHA256:AxWK4WLxmBGeucYq7pQUMk7eY4x/EpzGOxr1PD+azao", Send: out.send,
		Claim:   func(h string) (proto.Identity, error) { return proto.Identity{ID: "n", Label: h}, nil },
		Now:     func() time.Time { return now },
		Top:     func(string) (proto.Leaderboard, error) { return sampleTop(), nil },
		Profile: func(string) (proto.Profile, error) { return sampleProfile(), nil },
		Replay:  func(string) (proto.Replay, error) { return sampleReplay(), nil },
	})
	a.Update(ServerMsg(proto.Encode(0, proto.Presence{Online: 412, Terminal: 252, Web: 160, AtSea: 37, Queue: 9})))
	return a
}

func feed(a *App, ms ...proto.Message) {
	for _, m := range ms {
		a.Update(ServerMsg(proto.Encode(0, m)))
	}
}

func keys(a *App, ks ...string) {
	for _, k := range ks {
		a.Update(keyMsg(k))
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	}
	return tea.KeyPressMsg{Code: rune(k[0]), Text: k}
}

func view(a *App, w, h int, ascii bool) string {
	a.opts.ASCII = ascii
	a.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	a.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return ansi.Strip(a.View().Content)
}

// screens builds every screen in a known state.
func screens() map[string]func() *App {
	return map[string]func() *App{
		"menu_guest": func() *App {
			a := app(true, &sent{}, t0)
			feed(a, proto.Ticker{Items: []proto.TickerItem{
				{Match: "m1", Mode: "classic", Winner: "gmarlow", Loser: "vexer", Reason: "sunk", Shots: 52},
				{Match: "m2", Mode: "salvo", Winner: "kestrel", Loser: "tidewatch", Reason: "resign", Shots: 31, Rating: 1773},
			}})
			return a
		},
		"watch": func() *App {
			a := app(false, &sent{}, t0)
			feed(a, proto.Lobby{Games: []proto.LiveGame{
				{Match: "ex", Mode: "classic", Exhibition: true, Seats: [2]proto.Seat{{Label: "kraken", Client: "bot"}, {Label: "sonar", Client: "bot"}}},
				{Match: "r1", Mode: "salvo", Rated: true, Seats: [2]proto.Seat{{Label: "kestrel", Rating: 1773}, {Label: "vexer", Rating: 1702}}, Viewers: 3},
			}})
			keys(a, "down", "down", "down", "down", "enter")
			return a
		},
		"menu_bots": func() *App {
			a := app(false, &sent{}, t0)
			keys(a, "down", "down", "enter")
			return a
		},
		"claim": func() *App {
			a := app(true, &sent{}, t0)
			keys(a, "c", "k", "e", "s", "t", "r", "e", "l")
			return a
		},
		"queue": func() *App {
			a := app(false, &sent{}, t0.Add(14*time.Second))
			a.queueAt = t0
			feed(a, proto.QueueStatus{Mode: "classic", TC: "2+1", Ranked: true, Window: 75, Searching: true, WaitingMs: 14000})
			a.queueAt = t0
			return a
		},
		"room": func() *App {
			a := app(false, &sent{}, t0)
			feed(a, proto.RoomStatus{Code: "XK4P", Mode: "salvo", TC: "5+3"})
			return a
		},
		"placement": func() *App {
			f := newFixture(game.Classic, true)
			a := app(false, &sent{}, t0.Add(13*time.Second))
			feed(a, f.snapshot(0))
			keys(a, "right", "right", "enter", "down", "down", "r", "enter")
			return a
		},
		"battle": func() *App {
			f := newFixture(game.Classic, true).place().shots(30)
			a := app(false, &sent{}, f.now)
			feed(a, f.snapshot(f.c.S.Game.Turn()))
			return a
		},
		"battle_salvo": func() *App {
			f := newFixture(game.Salvo, false).place().shots(4)
			a := app(false, &sent{}, f.now)
			feed(a, f.snapshot(f.c.S.Game.Turn()))
			keys(a, "enter", "right", "enter")
			return a
		},
		"spectate": func() *App {
			f := newFixture(game.Classic, true).place().shots(40)
			a := app(false, &sent{}, f.now)
			feed(a, f.snapshot(match.Spectator))
			return a
		},
		"game_over": func() *App {
			f := newFixture(game.Classic, true).place().shots(400)
			f.c.SetEnd(match.End{Rated: f.c.S.End.Rated, Deltas: [2]int{12, -12}})
			a := app(false, &sent{}, f.now)
			feed(a, f.snapshot(0))
			return a
		},
		"top": func() *App {
			a := app(false, &sent{}, t0)
			a.Update(a.openTop()())
			a.key("down")
			return a
		},
		"profile": func() *App {
			a := app(false, &sent{}, t0)
			a.Update(a.openProfile("kestrel", scrMenu)())
			return a
		},
		"replay": func() *App {
			a := app(false, &sent{}, t0)
			a.Update(a.openReplay("x", scrMenu)())
			for range 9 {
				a.key("right")
			}
			return a
		},
		"open_web": func() *App {
			a := app(false, &sent{}, t0)
			a.opts.OpenWeb = func() (string, error) { return "https://battlesship.com/link/K7Q-2MX", nil }
			_, cmd := a.Update(keyMsg("w"))
			a.Update(cmd())
			return a
		},
		"help": func() *App {
			a := app(false, &sent{}, t0)
			keys(a, "?")
			return a
		},
	}
}

// Golden files are the reviewable record of every screen. Update them with:
// go test ./internal/tui -update
func TestScreensGolden(t *testing.T) {
	for name, build := range screens() {
		for _, size := range []struct {
			w, h  int
			ascii bool
			tag   string
		}{{80, 24, false, "80x24"}, {80, 24, true, "80x24_ascii"}, {120, 36, false, "120x36"}} {
			t.Run(name+"_"+size.tag, func(t *testing.T) {
				out := view(build(), size.w, size.h, size.ascii)
				golden.RequireEqual(t, []byte(out))
				lines := strings.Split(out, "\n")
				if len(lines) > size.h {
					t.Fatalf("%d lines, terminal has %d", len(lines), size.h)
				}
				for i, l := range lines {
					if w := ansi.StringWidth(l); w > size.w {
						t.Fatalf("line %d is %d wide, terminal is %d: %q", i, w, size.w, l)
					}
				}
			})
		}
	}
}

func TestTooSmall(t *testing.T) {
	out := view(app(false, &sent{}, t0), 60, 20, false)
	if !strings.Contains(out, "Make me bigger") {
		t.Fatal(out)
	}
}

func TestPlacementSendsAValidFleet(t *testing.T) {
	out := &sent{}
	a := app(false, out, t0)
	feed(a, newFixture(game.Classic, false).snapshot(0))
	// Place each ship horizontally on its own row, the last one rotated.
	keys(a, "enter", "down", "enter", "down", "enter", "down", "enter", "down", "r", "enter")
	place, ok := out.last().(proto.PlaceSubmit)
	if !ok {
		t.Fatalf("sent %T", out.last())
	}
	if _, err := proto.ToLayout(place.Layout); err != nil {
		t.Fatalf("invalid fleet sent: %v", err)
	}
	// Overlapping placement is refused locally.
	out2 := &sent{}
	b := app(false, out2, t0)
	feed(b, newFixture(game.Classic, false).snapshot(0))
	keys(b, "enter", "enter")
	if len(b.match.placing) != 1 {
		t.Fatalf("overlap accepted: %d placed", len(b.match.placing))
	}
	keys(b, "a")
	if p, ok := out2.last().(proto.PlaceSubmit); !ok || len(p.Layout) != 0 {
		t.Fatal("a did not ask for auto-placement")
	}
}

func TestSalvoFiresAFullVolley(t *testing.T) {
	f := newFixture(game.Salvo, false).place()
	out := &sent{}
	a := app(false, out, f.now)
	feed(a, f.snapshot(0))
	for i := range 4 {
		keys(a, "enter", "right")
		if len(out.msgs) != 0 {
			t.Fatalf("fired after %d of 5 targets", i+1)
		}
	}
	keys(a, "enter")
	fire, ok := out.last().(proto.Fire)
	if !ok || len(fire.Cells) != 5 {
		t.Fatalf("sent %+v", out.last())
	}
}

// A click on a cell of the enemy board fires at exactly that cell, at both
// sizes and with the screen centered.
func TestClickFiresAtTheCellUnderTheMouse(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 36}, {101, 30}} {
		f := newFixture(game.Classic, false).place()
		out := &sent{}
		a := app(false, out, f.now)
		feed(a, f.snapshot(0))
		screen := view(a, size[0], size[1], false)
		// Find the enemy board's "7" row and its column E on screen.
		lines := strings.Split(screen, "\n")
		target := game.At(6, 4) // E7
		x, y := -1, -1
		for i, l := range lines {
			if idx := strings.Index(l, "Enemy waters"); idx >= 0 {
				rowLine := lines[i+2+6*a.geom.rowH]
				panelX := ansi.StringWidth(l[:idx]) - 3
				y = i + 2 + 6*a.geom.rowH
				x = panelX + 3 + 4*a.geom.unit + a.geom.unit - 1
				_ = rowLine
			}
		}
		if x < 0 {
			t.Fatalf("%v: no enemy board on screen", size)
		}
		a.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		fire, ok := out.last().(proto.Fire)
		if !ok || fire.Cells[0] != target.String() {
			t.Fatalf("%v: click at (%d,%d) sent %+v, want %v\n%s", size, x, y, out.last(), target, screen)
		}
	}
}

func TestFinishedVerifiesTheFleet(t *testing.T) {
	f := newFixture(game.Classic, true).place().shots(400)
	a := app(false, &sent{}, f.now)
	feed(a, f.snapshot(0))
	if a.match.verified != [2]int{1, 1} {
		t.Fatalf("verified %v", a.match.verified)
	}
	// A tampered salt fails.
	s := f.snapshot(0)
	s.Result.Reveal[1].Salt = strings.Repeat("00", 32)
	b := app(false, &sent{}, f.now)
	feed(b, s)
	if b.match.verified[1] != -1 {
		t.Fatal("a wrong salt verified")
	}
}

// The exhibition is never saved, so its end offers no replay link.
func TestExhibitionEndHasNoReplay(t *testing.T) {
	f := newFixture(game.Classic, true).place().shots(400)
	a := app(false, &sent{}, f.now)
	feed(a, f.snapshot(0))
	if !strings.Contains(view(a, 100, 40, false), "replay:") {
		t.Fatal("a saved game lost its replay link")
	}
	s := f.snapshot(0)
	s.Exhibition = true
	b := app(false, &sent{}, f.now)
	feed(b, s)
	if strings.Contains(view(b, 100, 40, false), "replay:") {
		t.Fatal("the exhibition offers a replay")
	}
}

// The full Bubble Tea loop: start, render the menu, quit on q.
func TestProgramQuits(t *testing.T) {
	tm := teatest.NewTestModel(t, app(true, &sent{}, t0), teatest.WithInitialTermSize(80, 24))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("Quick play"))
	}, teatest.WithDuration(3*time.Second))
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

func FuzzClean(f *testing.F) {
	for _, s := range []string{"kestrel", "\x1b]52;c;ZXZpbA==\x07", "\x1b[2J\x1b[H", "a\u202Eb", "\x9b31m", "ok\r\nnext", "\x1bP+q\x1b\\"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := clean(s)
		for _, r := range out {
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
				t.Fatalf("clean(%q) kept %U", s, r)
			}
		}
	})
}

// A hostile name reaches the screen as plain text: no clipboard write, no
// screen clear, no cursor moves.
func TestHostileNamesAreDrawnInert(t *testing.T) {
	f := newFixture(game.Classic, false).place()
	s := f.snapshot(0)
	s.Seats[1].Label = "evil\x1b]52;c;cm0gLXJmIH4=\x07\x1b[2J\x1b[10;10H\u202Eboss"
	a := app(false, &sent{}, f.now)
	feed(a, s, proto.Error{Code: "x", Message: "\x1b]0;pwned\x07oops"})
	out := a.View().Content
	for _, bad := range []string{"\x1b]52", "\x1b[2J", "\x1b[10;10H", "\x1b]0;", "\u202E"} {
		if strings.Contains(out, bad) {
			t.Fatalf("screen contains %q", bad)
		}
	}
	if !strings.Contains(ansi.Strip(out), "evil") {
		t.Fatal("the name was dropped instead of cleaned")
	}
}

func TestClaimSubmits(t *testing.T) {
	a := app(true, &sent{}, t0)
	keys(a, "c", "K", "e", "s", "t", "r", "e", "l")
	_, cmd := a.Update(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("enter did not submit the claim")
	}
	a.Update(cmd())
	if a.me.Label != "kestrel" || a.me.Guest || a.screen != scrMenu || !strings.Contains(a.flash, "Welcome aboard") {
		t.Fatalf("after claim: %+v screen %v flash %q", a.me, a.screen, a.flash)
	}
}

func sampleTop() proto.Leaderboard {
	lb := proto.Leaderboard{Pool: "classic"}
	for i, h := range []string{"vexer", "kestrel", "marlow", "tidewater", "osprey", "bilge_rat", "nautilus"} {
		lb.Rows = append(lb.Rows, proto.LeaderRow{Rank: i + 1, Handle: h, Rating: 1810 - 37*i, RD: 60 + i, Games: 40 - i, Wins: 30 - 2*i, Losses: 10 + i})
	}
	return lb
}

func sampleProfile() proto.Profile {
	p := proto.Profile{
		Handle: "kestrel", Games: 48, Accuracy: 41, ShotsToWin: 58.3,
		Pools: []proto.PoolStats{
			{Pool: "classic", Rating: 1773, RD: 61, Rank: 2, Games: 39, Wins: 28, Losses: 11},
			{Pool: "salvo", Rating: 1544, RD: 140, Provisional: true, Games: 6, Wins: 4, Losses: 2},
		},
		FirstShots: make([]int, 100), Placement: make([]int, 100),
	}
	for i := range 40 {
		p.Pools[0].History = append(p.Pools[0].History, proto.RatingPoint{At: int64(i), Rating: 1500 + 7*i - 20*(i%3)})
	}
	for i := range 100 {
		p.FirstShots[i] = (i * 7) % 11 / 3
		p.Placement[i] = (i%10 + i/10) % 6
	}
	for i, o := range []string{"vexer", "marlow", "Dinghy", "osprey", "tidewater", "nautilus"} {
		res, d := "win", 9+i
		if i%3 == 1 {
			res, d = "loss", -11
		}
		p.Recent = append(p.Recent, proto.GameLine{ID: "g" + o, Pool: "classic", Rated: o != "Dinghy", Opponent: o, Result: res, Reason: "sunk", Delta: d, Shots: 50 + i})
	}
	return p
}

// sampleReplay is a real game: placed by the engine, eight volleys, a resignation.
func sampleReplay() proto.Replay {
	cfg := match.Config{
		ID: "REPLAY01", Mode: game.Classic, TC: clock.Blitz,
		Seats: [2]match.Seat{{Player: "a", Label: "kestrel", Client: "ssh"}, {Player: "b", Label: "vexer", Client: "web"}},
	}
	c := match.New(cfg, t0, rand.New(rand.NewPCG(3, 3)))
	_, _ = c.Place(t0, 0, nil)
	_, _ = c.Place(t0, 1, nil)
	for i := range 8 {
		p := c.S.Game.Turn()
		if _, err := c.Fire(t0.Add(time.Duration(i+1)*time.Second), p, []game.Cell{game.Cell(11*i + p)}); err != nil {
			panic(err)
		}
	}
	_, _ = c.Resign(t0.Add(time.Minute), c.S.Game.Turn())
	var evs []match.Event
	for _, e := range c.Log {
		evs = append(evs, e.Event)
	}
	r, err := match.Replay(evs)
	if err != nil {
		panic(err)
	}
	return r
}

func TestRecordScreens(t *testing.T) {
	a := app(false, &sent{}, t0)
	var asked string
	a.opts.Top = func(pool string) (proto.Leaderboard, error) { asked = pool; return sampleTop(), nil }
	a.opts.Profile = func(h string) (proto.Profile, error) { asked = h; return sampleProfile(), nil }
	a.opts.Replay = func(id string) (proto.Replay, error) { asked = id; return sampleReplay(), nil }
	run := func(cmd tea.Cmd) {
		if cmd != nil {
			a.Update(cmd())
		}
	}
	run(a.openTop())
	run(a.key("tab"))
	if asked != "salvo" {
		t.Fatalf("tab asked for %q", asked)
	}
	a.key("down")
	run(a.key("enter"))
	if asked != "kestrel" || a.screen != scrProfile {
		t.Fatalf("enter on row 2 opened %q (screen %v)", asked, a.screen)
	}
	a.key("down")
	run(a.key("enter"))
	if asked != "gmarlow" || a.screen != scrReplay {
		t.Fatalf("enter on a recent game opened %q", asked)
	}
	a.key("end")
	if !strings.Contains(ansi.Strip(a.View().Content), "volley 8 of 8") {
		t.Fatal("end did not jump to the last volley")
	}
	a.key("esc")
	if a.screen != scrProfile {
		t.Fatalf("esc from a replay went to %v", a.screen)
	}
	a.key("esc")
	if a.screen != scrTop {
		t.Fatalf("esc from a profile went to %v", a.screen)
	}
}

func TestLive(t *testing.T) {
	out := &sent{}
	a := app(false, out, t0)
	feed(a, proto.Lobby{Games: []proto.LiveGame{{Match: "ex", Mode: "classic", Exhibition: true, Seats: [2]proto.Seat{{Label: "kraken", Client: "bot"}, {Label: "sonar", Client: "bot"}}}}})
	keys(a, "down", "down", "down", "down", "enter", "enter")
	if s, ok := out.last().(proto.Spectate); !ok || s.Match != "ex" {
		t.Fatalf("watch sent %+v", out.last())
	}
	// A spectator of Kraken sees its odds as shades of water.
	f := newFixture(game.Classic, true).place().shots(10)
	snap := f.snapshot(match.Spectator)
	snap.Seats[0] = proto.Seat{Label: "kraken", Client: "bot"}
	snap.Heat = make([]int, game.Cells)
	snap.Heat[99] = 99
	feed(a, snap)
	if b := a.match.heatBoard(); b != 1 {
		t.Fatalf("heat board %d", b)
	}
	if _, col := a.match.boardCells(a.theme, 1)(game.Cell(99)); col != design.Sonar {
		t.Fatalf("the likeliest cell is %v", col)
	}
	keys(a, "1") // spectators cannot emote
	if _, ok := out.last().(proto.Emote); ok {
		t.Fatal("a spectator sent an emote")
	}
	keys(a, "esc")
	if s, ok := out.last().(proto.Spectate); !ok || s.Match != "" || a.screen != scrMenu {
		t.Fatalf("esc sent %+v", out.last())
	}
	// Players emote with 1–5 and see the other side's.
	feed(a, f.snapshot(0))
	keys(a, "1")
	if e, ok := out.last().(proto.Emote); !ok || e.Emote != "gg" {
		t.Fatalf("1 sent %+v", out.last())
	}
	feed(a, proto.MatchEvent{Match: snap.Match, Kind: "emote", Player: 1, Emote: "wow"})
	if v := ansi.Strip(a.View().Content); !strings.Contains(v, ": wow") {
		t.Fatalf("emote not shown:\n%s", v)
	}
}

// A tick on a screen without clocks reuses the last frame instead of
// rendering again; a server message renders afresh.
func TestIdleTickReusesTheFrame(t *testing.T) {
	a := app(false, &sent{}, t0)
	first := a.View().Content
	a.frameText = "sentinel" // a fresh render would overwrite it
	a.Update(tickMsg(t0))
	if got := a.View().Content; got != "sentinel" {
		t.Fatal("an idle tick rendered the menu again")
	}
	feed(a, proto.Presence{Online: 7})
	if got := a.View().Content; got == "sentinel" || got == first {
		t.Fatal("a server message did not redraw")
	}
	a.screen = scrQueue
	a.frameText = "sentinel"
	a.Update(tickMsg(t0))
	if a.View().Content == "sentinel" {
		t.Fatal("the queue's clock did not move")
	}
}
