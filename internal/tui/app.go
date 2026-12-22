package tui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// Options configure a session; they come from the SSH layer.
type Options struct {
	ASCII       bool
	Seed        uint64
	Identity    proto.Identity
	Fingerprint string                                       // SSH key fingerprint, "" without a key
	Send        func(proto.Message)                          // to the server
	Claim       func(handle string) (proto.Identity, error)  // nil when claiming is impossible
	OpenWeb     func() (url string, err error)               // nil for guests: makes a sign-in link
	Top         func(pool string) (proto.Leaderboard, error) // the public record; nil: no such screens
	Profile     func(handle string) (proto.Profile, error)
	Replay      func(id string) (proto.Replay, error)
	ReplayID    string // replay to open on start
	Join        string // room code to join on start
	Watch       string // match to watch on start
	Now         func() time.Time
}

// ServerMsg delivers a server envelope into the program.
type ServerMsg proto.Envelope

type claimedMsg struct {
	id  proto.Identity
	err error
}

type openedMsg struct {
	url string
	err error
}

type screen int

const (
	scrMenu screen = iota
	scrBots
	scrRooms
	scrClaim
	scrQueue
	scrRoom
	scrJoin
	scrMatch
	scrHelp
	scrOpen
	scrTop
	scrProfile
	scrReplay
	scrWatch
)

// tickerKeep is how many results the client remembers.
const tickerKeep = 8

// App is the whole terminal client.
type App struct {
	opts     Options
	theme    Theme
	w, h     int
	screen   screen
	back     screen // where esc from help goes
	me       proto.Identity
	presence proto.Presence
	flash    string

	// The last frame, reused when a tick changes nothing on screen: a
	// terminal idling in the menu then costs no render (see the README's
	// load test; renders are what a busy server spends its CPU on).
	frameText string
	idle      bool

	sel     int    // menu selection
	mode    string // classic | salvo
	tc      string // 2+1 | 5+3
	input   string // claim / join text field
	queue   proto.QueueStatus
	queueAt time.Time
	room    proto.RoomStatus
	openURL string
	rec     records
	lobby   []proto.LiveGame
	ticker  []proto.TickerItem // newest first
	match   *matchView
	frame   int

	// mouse: where the match canvas sits on screen, and its boards
	matchOrigin [2]int
	boardOrigin [2][2]int
	geom        boardGeom
}

// New builds the client.
func New(opts Options) *App {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Send == nil {
		opts.Send = func(proto.Message) {}
	}
	a := &App{
		opts: opts, theme: NewTheme(colorprofile.TrueColor, opts.ASCII), me: opts.Identity,
		mode: "classic", tc: "2+1", rec: records{pool: "classic"},
	}
	a.me.Label = clean(a.me.Label)
	if !a.me.Guest {
		a.flash = design.Copy.YouWelcomeBack(a.me.Label)
	}
	return a
}

// Init starts the clock tick and any join/watch the session asked for.
func (a *App) Init() tea.Cmd {
	switch {
	case a.opts.Join != "":
		a.opts.Send(proto.RoomJoin{Code: a.opts.Join})
	case a.opts.Watch != "":
		a.opts.Send(proto.Spectate{Match: a.opts.Watch})
	case a.opts.ReplayID != "":
		return tea.Batch(secondTick(), a.openReplay(a.opts.ReplayID, scrMenu))
	}
	return secondTick()
}

func (a *App) now() time.Time { return a.opts.Now() }

func (a *App) big() bool {
	return a.w >= design.LayoutBigCols && a.h >= design.LayoutBigRows
}

// Update handles input, server messages and ticks.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, tick := msg.(tickMsg)
	a.idle = tick && !a.timed()
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		a.theme = NewTheme(msg.Profile, a.opts.ASCII)
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
	case tickMsg:
		a.frame++
		return a, secondTick()
	case ServerMsg:
		a.server(proto.Envelope(msg))
	case topMsg, profileMsg, replayMsg:
		a.recordMsg(msg)
	case openedMsg:
		if msg.err != nil {
			a.flash = "could not make a link, try again"
			a.screen = scrMenu
			return a, nil
		}
		a.openURL = msg.url
	case claimedMsg:
		if msg.err != nil {
			a.flash = msg.err.Error()
			return a, nil
		}
		a.me = msg.id
		a.flash = design.Copy.ClaimDone(msg.id.Label)
		a.screen = scrMenu
	case tea.KeyPressMsg:
		return a, a.key(msg.String())
	case tea.MouseClickMsg:
		a.mouse(msg.Mouse())
	}
	return a, nil
}

func (a *App) server(env proto.Envelope) {
	m, err := proto.Decode(env)
	if err != nil {
		return
	}
	m = cleanIn(m)
	now := a.now()
	switch m := m.(type) {
	case proto.Hello:
		a.me = m.You
	case proto.Presence:
		a.presence = m
	case proto.Lobby:
		a.lobby = m.Games
	case proto.Ticker:
		items := slices.Clone(m.Items)
		slices.Reverse(items)
		a.ticker = append(items, a.ticker...)[:min(len(items)+len(a.ticker), tickerKeep)]
	case proto.QueueStatus:
		a.queue = m
		if m.Searching {
			if a.screen != scrQueue {
				a.queueAt = now.Add(-time.Duration(m.WaitingMs) * time.Millisecond)
			}
			a.screen = scrQueue
		} else if a.screen == scrQueue {
			a.screen = scrMenu
		}
	case proto.RoomStatus:
		a.room, a.screen = m, scrRoom
	case proto.MatchSnapshot:
		fromQueue := a.screen == scrQueue
		if a.match != nil && a.match.s.Match == m.Match {
			a.match.reset(m, now)
		} else {
			a.match = newMatchView(m, now)
		}
		for p, seat := range m.Seats {
			if p != m.You && seat.Client == "bot" && fromQueue && !a.queue.Ranked {
				a.match.msg = design.Copy.QueueBotFallback()
			}
		}
		if a.screen != scrHelp {
			a.screen = scrMatch
		}
		a.flash = ""
	case proto.MatchEvent:
		if a.match != nil && a.match.s.Match == m.Match {
			a.match.apply(m, now)
		}
	case proto.Error:
		a.flash = m.Message
		if a.match != nil && a.screen == scrMatch {
			a.match.msg = m.Message
		}
	}
}

func (a *App) key(k string) tea.Cmd {
	if k == "ctrl+c" {
		return tea.Quit
	}
	typing := a.screen == scrClaim || a.screen == scrJoin
	if !typing {
		switch k {
		case "?":
			if a.screen != scrHelp {
				a.back, a.screen = a.screen, scrHelp
			}
			return nil
		case "q":
			if a.screen == scrMenu || a.screen == scrHelp || a.screen == scrMatch {
				return tea.Quit
			}
		}
	}
	a.flash = ""
	switch a.screen {
	case scrHelp:
		if k == "esc" || k == "enter" {
			a.screen = a.back
		}
	case scrOpen:
		if k == "esc" || k == "enter" {
			a.screen, a.openURL = scrMenu, ""
		}
	case scrMenu, scrBots, scrRooms, scrWatch:
		return a.menuKey(k)
	case scrTop, scrProfile, scrReplay:
		return a.recordKey(k)
	case scrClaim:
		return a.textKey(k, 16, func(s string) tea.Cmd {
			h := auth.NormalizeCallsign(s)
			if err := auth.ValidateCallsign(h); err != nil {
				a.flash = err.Error()
				return nil
			}
			claim := a.opts.Claim
			return func() tea.Msg { id, err := claim(h); return claimedMsg{id, err} }
		})
	case scrJoin:
		return a.textKey(k, 4, func(s string) tea.Cmd {
			a.opts.Send(proto.RoomJoin{Code: strings.ToUpper(s)})
			return nil
		})
	case scrQueue:
		if k == "esc" {
			a.opts.Send(proto.QueueLeave{})
			a.screen = scrMenu
		}
	case scrRoom:
		if k == "esc" {
			a.opts.Send(proto.QueueLeave{})
			a.screen = scrMenu
		}
	case scrMatch:
		if a.match == nil {
			a.screen = scrMenu
			return nil
		}
		send, leave := a.match.key(k)
		if send != nil {
			a.opts.Send(send)
		}
		if leave {
			if a.match.me() < 0 {
				a.opts.Send(proto.Spectate{}) // stop watching
			}
			if k == "n" && a.match.me() >= 0 {
				a.opts.Send(proto.QueueJoin{Mode: a.match.s.Mode, TC: a.match.s.TC, Ranked: a.match.s.Rated})
			}
			a.match, a.screen = nil, scrMenu
		}
	}
	return nil
}

// textKey edits the text field; enter submits.
func (a *App) textKey(k string, maxLen int, submit func(string) tea.Cmd) tea.Cmd {
	switch k {
	case "esc":
		a.screen, a.input = scrMenu, ""
	case "enter":
		return submit(a.input)
	case "backspace":
		if a.input != "" {
			a.input = a.input[:len(a.input)-1]
		}
	default:
		if len(k) == 1 && len(a.input) < maxLen && k[0] > ' ' && k[0] < 0x7f {
			a.input += k
		}
	}
	return nil
}

type item struct {
	label string
	do    func(*App) tea.Cmd
}

func (a *App) items() []item {
	switch a.screen {
	case scrBots:
		var out []item
		for _, b := range []struct{ name, label string }{
			{"dinghy", design.Copy.MenuBotDinghy()}, {"sonar", design.Copy.MenuBotSonar()}, {"kraken", design.Copy.MenuBotKraken()},
		} {
			out = append(out, item{b.label, func(a *App) tea.Cmd {
				a.opts.Send(proto.BotPlay{Mode: a.mode, TC: a.tc, Bot: b.name})
				return nil
			}})
		}
		return out
	case scrWatch:
		var out []item
		for _, g := range a.lobby {
			label := fit(g.Seats[0].Label+" vs "+g.Seats[1].Label, 36) + " " + g.Mode
			switch {
			case g.Exhibition:
				label += " · " + design.Copy.LiveExhibition()
			case g.Rated:
				label += " · " + design.Copy.MatchRated()
			}
			if g.Viewers > 0 {
				label += " · " + design.Copy.LiveViewers(strconv.Itoa(g.Viewers))
			}
			out = append(out, item{label, func(a *App) tea.Cmd { a.opts.Send(proto.Spectate{Match: g.Match}); return nil }})
		}
		if len(out) == 0 {
			out = append(out, item{design.Copy.LiveNone(), func(a *App) tea.Cmd { return nil }})
		}
		return out
	case scrRooms:
		return []item{
			{design.Copy.MenuRoomCreate(), func(a *App) tea.Cmd { a.opts.Send(proto.RoomCreate{Mode: a.mode, TC: a.tc}); return nil }},
			{design.Copy.MenuRoomJoin(), func(a *App) tea.Cmd { a.screen, a.input = scrJoin, ""; return nil }},
		}
	}
	items := []item{
		{design.Copy.MenuQuickPlay(), func(a *App) tea.Cmd { a.opts.Send(proto.QueueJoin{Mode: a.mode, TC: a.tc}); return nil }},
		{design.Copy.MenuRanked(), func(a *App) tea.Cmd {
			a.opts.Send(proto.QueueJoin{Mode: a.mode, TC: a.tc, Ranked: true})
			return nil
		}},
		{design.Copy.MenuVsBot(), func(a *App) tea.Cmd { a.screen, a.sel = scrBots, 2; return nil }},
		{design.Copy.MenuRoom(), func(a *App) tea.Cmd { a.screen, a.sel = scrRooms, 0; return nil }},
		{design.Copy.MenuWatch(), func(a *App) tea.Cmd { a.screen, a.sel = scrWatch, 0; return nil }},
	}
	if a.opts.Top != nil {
		items = append(items, item{design.Copy.MenuLeaderboard(), func(a *App) tea.Cmd { return a.openTop() }})
	}
	if a.opts.Profile != nil && !a.me.Guest {
		items = append(items, item{design.Copy.MenuProfile(), func(a *App) tea.Cmd { return a.openProfile(a.me.Label, scrMenu) }})
	}
	return append(items, item{design.Copy.MenuHelp(), func(a *App) tea.Cmd { a.back, a.screen = scrMenu, scrHelp; return nil }})
}

func (a *App) menuKey(k string) tea.Cmd {
	items := a.items()
	switch k {
	case "up", "k":
		a.sel = (a.sel + len(items) - 1) % len(items)
	case "down", "j":
		a.sel = (a.sel + 1) % len(items)
	case "tab":
		a.mode = map[string]string{"classic": "salvo", "salvo": "classic"}[a.mode]
	case "t":
		a.tc = map[string]string{"2+1": "5+3", "5+3": "2+1"}[a.tc]
	case "c":
		if a.me.Guest && a.opts.Claim != nil && a.screen == scrMenu {
			a.screen, a.input = scrClaim, ""
		}
	case "w":
		if open := a.opts.OpenWeb; open != nil && a.screen == scrMenu {
			a.screen, a.openURL = scrOpen, ""
			return func() tea.Msg { u, err := open(); return openedMsg{u, err} }
		}
	case "esc":
		if a.screen != scrMenu {
			a.screen, a.sel = scrMenu, 0
		}
	case "enter", "space":
		a.sel = min(a.sel, len(items)-1)
		return items[a.sel].do(a)
	}
	return nil
}

func (a *App) mouse(m tea.Mouse) {
	if a.screen != scrMatch || a.match == nil {
		return
	}
	for p := range 2 {
		o := a.boardOrigin[p]
		x, y := m.X-a.matchOrigin[0]-o[0], m.Y-a.matchOrigin[1]-o[1]
		if c, ok := a.geom.cellAt(x, y); ok {
			if send := a.match.click(p, c, m.Button == tea.MouseRight); send != nil {
				a.opts.Send(send)
			}
			return
		}
	}
}

// ---- view ----

// View renders the current screen centered over the abyss.
// timed reports whether the screen shows time passing (clocks, the
// queue's sonar), so each tick must redraw it.
func (a *App) timed() bool { return a.screen == scrQueue || a.screen == scrMatch }

// View draws the screen, or reuses the last frame on an idle tick.
func (a *App) View() tea.View {
	t := a.theme
	var content string
	switch {
	case a.idle && a.frameText != "":
		content = a.frameText
	case a.w > 0 && (a.w < design.LayoutMinCols || a.h < design.LayoutMinRows):
		content = t.Fg(design.Foam).Render(design.Copy.TermTooSmall(
			strconv.Itoa(design.LayoutMinCols), strconv.Itoa(design.LayoutMinRows),
			strconv.Itoa(a.w), strconv.Itoa(a.h)))
		if a.w > 0 {
			content = lipgloss.Place(a.w, a.h, lipgloss.Center, lipgloss.Center, content)
		}
	default:
		content = a.render()
	}
	if !a.idle || a.frameText == "" {
		if a.opts.ASCII {
			content = asciiText.Replace(content)
		}
		a.frameText = content
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.BackgroundColor = t.Background()
	v.WindowTitle = design.Copy.AppName()
	return v
}

// render lays out header, body and footer on a canvas and centers it.
func (a *App) render() string {
	t := a.theme
	W := design.LayoutMinCols
	big := a.screen == scrMatch && a.big()
	if big {
		W = design.LayoutBigCols
	}
	var body block
	var footer string
	headline := ""
	bodyY := 2 // header, blank line
	switch a.screen {
	case scrMatch:
		now := a.now()
		var origins [2][2]int
		body, origins, a.geom = a.match.view(t, W, now, big)
		a.boardOrigin = origins
		footer = a.match.hints(t)
		headline = a.match.headline()
		bodyY = 1
	case scrHelp:
		body, footer = a.helpView(W), t.hints(hint{"esc", design.Copy.KeysBack()})
	case scrClaim:
		body, footer = a.claimView(W), t.hints(hint{"⏎", design.Copy.KeysClaim()}, hint{"esc", design.Copy.KeysBack()})
	case scrJoin:
		body, footer = a.joinView(W), t.hints(hint{"⏎", design.Copy.KeysJoin()}, hint{"esc", design.Copy.KeysBack()})
	case scrQueue:
		body, footer = a.queueView(W), t.hints(hint{"esc", design.Copy.KeysLeaveQueue()}, hint{"?", design.Copy.KeysHelp()})
	case scrRoom:
		body, footer = a.roomView(W), t.hints(hint{"esc", design.Copy.KeysCloseRoom()}, hint{"?", design.Copy.KeysHelp()})
	case scrOpen:
		body, footer = a.openView(W), t.hints(hint{"esc", design.Copy.KeysBack()})
	case scrTop:
		body, footer = a.topView(W), t.hints(hint{"↑↓", design.Copy.KeysSelect()}, hint{"⏎", design.Copy.KeysOpen()},
			hint{"tab", design.Copy.KeysPool()}, hint{"esc", design.Copy.KeysBack()})
	case scrProfile:
		body, footer = a.profileView(W), t.hints(hint{"↑↓", design.Copy.KeysSelect()}, hint{"⏎", design.Copy.KeysReplay()},
			hint{"tab", design.Copy.KeysPool()}, hint{"esc", design.Copy.KeysBack()})
	case scrReplay:
		body, footer = a.replayView(W), t.hints(hint{"←→", design.Copy.KeysStep()}, hint{"esc", design.Copy.KeysBack()})
		bodyY = 1
	default:
		body = a.menuView(W)
		hs := []hint{{"↑↓", design.Copy.KeysSelect()}, {"⏎", design.Copy.KeysOpen()}, {"tab", design.Copy.KeysMode()}, {"t", design.Copy.KeysClock()}}
		if a.me.Guest && a.opts.Claim != nil {
			hs = append(hs, hint{"c", design.Copy.KeysClaim()})
		}
		if a.opts.OpenWeb != nil && a.screen == scrMenu {
			hs = append(hs, hint{"w", design.Copy.KeysBrowser()})
		}
		if a.screen == scrMenu {
			hs = append(hs, hint{"?", design.Copy.KeysHelp()}, hint{"q", design.Copy.KeysQuit()})
		} else {
			hs = append(hs, hint{"esc", design.Copy.KeysBack()})
		}
		footer = t.hints(hs...)
	}
	parts := []block{text(W, a.header(W, headline))}
	if bodyY == 2 {
		parts = append(parts, text(W, ""))
	}
	parts = append(parts, body)
	if a.flash != "" && a.screen != scrMatch {
		parts = append(parts, text(W, "  "+t.Fg(design.Flare).Render(a.flash)))
	} else if a.screen != scrMatch {
		parts = append(parts, text(W, ""))
	}
	parts = append(parts, text(W, footer))
	canvas := below(parts...)
	offX, offY := max(0, (a.w-canvas.w)/2), max(0, (a.h-canvas.h())/2)
	a.matchOrigin = [2]int{offX, offY + bodyY}
	if a.w == 0 {
		return strings.Join(canvas.lines, "\n")
	}
	return lipgloss.Place(a.w, a.h, lipgloss.Center, lipgloss.Center, strings.Join(canvas.lines, "\n"))
}

func (a *App) header(w int, headline string) string {
	t := a.theme
	g := t.Set.Glyphs
	left := " " + t.wordmark()
	if headline != "" {
		left += "   " + t.Fg(design.Mist).Render(headline)
	}
	right := t.Fg(design.Sonar).Render(g.Online) + " " + t.Fg(design.Foam).Render(design.Copy.PresenceOnline(strconv.Itoa(a.presence.Online))) +
		"  " + t.Fg(design.Spray).Render(g.AtSea) + " " + t.Fg(design.Foam).Render(design.Copy.PresenceAtSea(strconv.Itoa(a.presence.AtSea))) + " "
	if m := a.match; a.screen == scrMatch && m != nil && m.s.Phase == "placement" && m.s.PlaceBy > 0 {
		left := time.Duration(m.s.PlaceBy-m.s.Clock.ServerNow)*time.Millisecond - a.now().Sub(m.clockAt)
		right = t.Fg(design.Sonar).Render(g.Clock+" "+design.Copy.PlacementDeployBy(clockText(max(left, 0))[1:])) + " "
	}
	gap := max(1, w-lipgloss.Width(left)-lipgloss.Width(right))
	return left + strings.Repeat(" ", gap) + right
}

func (a *App) menuView(w int) block {
	t := a.theme
	g := t.Set.Glyphs
	items := a.items()
	var lines []string
	for i, it := range items {
		if i == a.sel {
			lines = append(lines, " "+t.Fg(design.Sonar).Render(g.Pointer+" "+it.label))
		} else {
			lines = append(lines, "   "+t.Fg(design.Foam).Render(it.label))
		}
	}
	modeHelp := design.Copy.MenuModeShortClassic()
	if a.mode == "salvo" {
		modeHelp = design.Copy.MenuModeShortSalvo()
	}
	lines = append(lines, "", "   "+t.Fg(design.Foam).Render(design.Copy.MenuSettings(a.mode, a.tc)), "   "+t.Fg(design.Mist).Render(modeHelp))
	title := design.Copy.MenuPlay()
	switch a.screen {
	case scrBots:
		title = design.Copy.MenuChooseBot()
	case scrRooms:
		title = design.Copy.MenuRoom()
	case scrWatch:
		title = design.Copy.LiveTitle()
	}
	if a.screen == scrWatch { // long names: the whole width
		return indent(2, t.panel(title, lines, w-4))
	}
	leftW := 27
	play := t.panel(title, lines, leftW)
	p := a.presence
	share := 0
	if p.Online > 0 {
		share = 100 * p.Terminal / p.Online
	}
	sea := t.panel(design.Copy.MenuAtSea(), []string{
		" " + t.Fg(design.Sonar).Render(g.Online) + " " + t.Fg(design.Foam).Render(design.Copy.PresenceOnline(strconv.Itoa(p.Online))) +
			t.Fg(design.Mist).Render(" · "+design.Copy.PresenceTerminalShare(strconv.Itoa(share))),
		" " + t.Fg(design.Spray).Render(g.AtSea) + " " + t.Fg(design.Foam).Render(design.Copy.PresenceAtSea(strconv.Itoa(p.AtSea))),
		" " + t.Fg(design.Mist).Render(g.Clock) + " " + t.Fg(design.Foam).Render(design.Copy.MenuInQueue(strconv.Itoa(p.Queue))),
		"",
		" " + t.Fg(design.Mist).Render(design.Copy.MenuBrowserTwin()),
	}, w-4-leftW-1)
	if len(a.ticker) > 0 {
		var lines []string
		for _, x := range a.ticker[:min(len(a.ticker), 3)] {
			l := design.Copy.TickerShort(x.Winner, x.Loser, strconv.Itoa(x.Shots))
			lines = append(lines, " "+t.Fg(design.Foam).Render(fit(l, w-4-leftW-5)))
		}
		sea = below(sea, t.panel(design.Copy.TickerTitle(), lines, w-4-leftW-1))
	}
	you := " " + t.Fg(design.Foam).Bold(true).Render(a.me.Label)
	switch {
	case a.me.Guest && a.opts.Claim != nil:
		you = " " + t.Fg(design.Foam).Render(design.Copy.YouGuest(a.me.Label))
	case a.me.Guest:
		you = " " + t.Fg(design.Mist).Render(design.Copy.YouGuestNoKey(a.me.Label))
	}
	you += "   " + t.Fg(design.Sonar).Render(g.Online) + " " + t.Fg(design.Mist).Render("terminal")
	return indent(2, below(beside(1, play, sea), text(w-4, ""), t.panel(design.Copy.MenuYou(), []string{you}, w-4)))
}

func (a *App) claimView(w int) block {
	t := a.theme
	g := t.Set.Glyphs
	status := ""
	if a.input != "" {
		if err := auth.ValidateCallsign(auth.NormalizeCallsign(a.input)); err != nil {
			status = t.Fg(design.Flare).Render(err.Error())
		} else {
			status = t.Fg(design.Sonar).Render(g.Verified + " " + design.Copy.ClaimOk())
		}
	}
	body := []string{
		"",
		"  " + t.Fg(design.Foam).Render(design.Copy.ClaimIntro()),
		"",
		"  " + fit(t.Fg(design.Mist).Render(design.Copy.ClaimLabel()), 10) + t.Fg(design.Sonar).Render(g.Pointer+" ") + t.Fg(design.Foam).Render(a.input+"█"),
		"  " + strings.Repeat(" ", 10) + t.Fg(design.Mist).Render(design.Copy.ClaimRules()),
		"",
		"  " + status,
		"",
		"  " + fit(t.Fg(design.Mist).Render(design.Copy.ClaimKey()), 10) + t.Fg(design.Foam).Render(a.opts.Fingerprint),
		"",
	}
	return indent(2, t.panel(design.Copy.ClaimTitle(), body, w-4))
}

func (a *App) joinView(w int) block {
	t := a.theme
	g := t.Set.Glyphs
	body := []string{
		"",
		"  " + fit(t.Fg(design.Mist).Render(design.Copy.RoomCodeLabel()), 8) + t.Fg(design.Sonar).Render(g.Pointer+" ") +
			t.Fg(design.Foam).Bold(true).Render(strings.ToUpper(a.input)+"█"),
		"",
	}
	return indent(20, t.panel(design.Copy.RoomJoinTitle(), body, 40))
}

func (a *App) queueView(w int) block {
	t := a.theme
	q := a.queue
	kind := design.Copy.QueueQuick()
	if q.Ranked {
		kind = design.Copy.QueueRanked()
	}
	wait := a.now().Sub(a.queueAt)
	rating := "1500"
	body := []string{
		"",
		"   " + a.sonarLine(13),
		"",
	}
	for _, l := range wrap(design.Copy.QueueSearching("±"+strconv.Itoa(q.Window), rating), 32) {
		body = append(body, "   "+t.Fg(design.Foam).Render(l))
	}
	body = append(body, "",
		"   "+fit(t.Fg(design.Mist).Render(design.Copy.QueueElapsed()), 12)+t.Fg(design.Foam).Render(clockText(wait)[1:]),
		"   "+fit(t.Fg(design.Mist).Render(design.Copy.QueueCaptains()), 12)+t.Fg(design.Foam).Render(design.Copy.QueueSearchingCount(strconv.Itoa(a.presence.Queue))),
		"")
	return indent(20, t.panel(kind+" · "+q.Mode+" · "+q.TC, body, 40))
}

// sonarLine is the queue screen's ping, sweeping a row of n cells.
func (a *App) sonarLine(n int) string {
	t := a.theme
	g := t.Set.Glyphs
	parts := make([]string, n)
	origin := n / 2
	for x := range n {
		glyph, c := g.Water, design.Swell
		switch SonarLevel(x, 0, origin, 0, (a.frame*4)%(design.MotionPingFrames+design.MotionPingRestFrames)) {
		case 4:
			glyph, c = g.Splash4, design.Sonar
		case 3:
			glyph, c = g.Splash3, design.Sonar
		case 2:
			glyph, c = g.Splash2, design.Spray
		case 1:
			glyph, c = g.Splash1, design.Swell
		}
		parts[x] = t.Fg(c).Render(glyph)
	}
	return strings.Join(parts, " ")
}

// openView is "open in browser": a QR code with the link it encodes
// beside it, so it fits 80×24.
func (a *App) openView(w int) block {
	t := a.theme
	if a.openURL == "" {
		return indent(2, t.panel(design.Copy.OpenTitle(), []string{"", " " + t.Fg(design.Mist).Render("…"), ""}, w-4))
	}
	var qr []string
	if !t.isASCII() {
		qr = t.qrLines(a.openURL)
	}
	qrW := 0
	if len(qr) > 0 {
		qrW = lipgloss.Width(qr[0]) + 3
	}
	textW := w - 4 - 2 - 1 - qrW
	text := []string{""}
	for _, l := range wrap(design.Copy.OpenScan(a.me.Label), textW) {
		text = append(text, t.Fg(design.Foam).Render(l))
	}
	text = append(text, "", t.Fg(design.Sonar).Render(a.openURL), "", t.Fg(design.Mist).Render(design.Copy.OpenExpires()))
	rows := max(len(qr), len(text))
	body := make([]string, rows)
	for i := range rows {
		left := ""
		if i < len(qr) {
			left = qr[i] + "   "
		} else if qrW > 0 {
			left = strings.Repeat(" ", qrW)
		}
		right := ""
		if i < len(text) {
			right = text[i]
		}
		body[i] = " " + left + right
	}
	return indent(2, t.panel(design.Copy.OpenTitle(), body, w-4))
}

func (a *App) roomView(w int) block {
	t := a.theme
	r := a.room
	body := []string{
		"",
		"   " + t.Fg(design.Sonar).Bold(true).Render(strings.Join(strings.Split(r.Code, ""), " ")),
		"",
		"   " + t.Fg(design.Foam).Render(design.Copy.RoomShare()),
		"   " + t.Fg(design.Sonar).Render(design.Copy.AppSshCommand()+" join "+r.Code),
		"",
		"   " + t.Fg(design.Mist).Render(design.Copy.RoomWaiting()),
		"",
	}
	return indent(16, t.panel(design.Copy.RoomTitle()+" · "+r.Mode+" · "+r.TC, body, 48))
}

func (a *App) helpView(w int) block {
	t := a.theme
	g := t.Set.Glyphs
	foam, mist := t.Fg(design.Foam), t.Fg(design.Mist)
	how := []string{" " + foam.Render(design.Copy.HelpGoal()), ""}
	for k := range game.Kind(game.NumKinds) {
		how = append(how, " "+fit(foam.Render(shipName(k)), 13)+foam.Render(strings.TrimSpace(strings.Repeat(g.Ship+" ", k.Len()))))
	}
	how = append(how, " "+mist.Render(design.Copy.HelpTouch()), "")
	for _, l := range []string{design.Copy.HelpClassic(), design.Copy.HelpSalvo(), design.Copy.HelpNoExtra(), design.Copy.HelpClock(), design.Copy.HelpEnd(), design.Copy.HelpRanked()} {
		how = append(how, " "+mist.Render(l))
	}
	key := func(k, label string) string { return " " + fit(t.Fg(design.Sonar).Render(k), 14) + foam.Render(label) }
	keys := []string{
		key(t.keyName("←↑→↓")+" / hjkl", design.Copy.HelpKeyAim()),
		key(t.keyName("⏎")+" / space", design.Copy.HelpKeyFire()),
		key("r", design.Copy.HelpKeyRotate()),
		key("a", design.Copy.KeysAuto()),
		key("tab / t", design.Copy.HelpKeyMode()),
		key("?", design.Copy.KeysHelp()),
		key("esc / q", design.Copy.KeysBack()+" · "+design.Copy.KeysQuit()),
		"",
		" " + mist.Render(design.Copy.HelpMouse()),
	}
	for len(keys) < len(how) {
		keys = append(keys, "")
	}
	by := " " + mist.Render(design.Copy.AppMadeBy()+" "+design.Copy.AppAuthor()+" · "+design.Copy.AppAuthorSite())
	return indent(2, below(beside(1, t.panel(design.Copy.HelpTitle(), how, 38), t.panel(design.Copy.HelpKeysTitle(), keys, w-4-39)), text(w-4, "", by, " "+mist.Render(design.Copy.AppReportAsk(design.Copy.AppReportAddress())))))
}

// asciiText swaps the non-ASCII runes copy uses, one cell for one cell so
// layout is unchanged (glyphs and borders are swapped by Set, key names in
// hints).
var asciiText = strings.NewReplacer("…", ".", "·", "-", "▲", "+", "▼", "-", "→", ">", "█", "_", "±", "~")
