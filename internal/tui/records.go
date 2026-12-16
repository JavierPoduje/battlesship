package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// The public record: leaderboard, profiles and replays. The data comes
// from Options callbacks (the server's store), never over the game socket.

type topMsg struct {
	lb  proto.Leaderboard
	err error
}

type profileMsg struct {
	p   proto.Profile
	err error
}

type replayMsg struct {
	r   proto.Replay
	err error
}

// records is what the record screens hold.
type records struct {
	pool    string // leaderboard and profile graph pool
	top     *proto.Leaderboard
	prof    *proto.Profile
	rep     *proto.Replay
	step    int    // replay: volleys shown
	back    screen // where esc goes from a profile
	repBack screen // where esc goes from a replay
	loading bool
}

func (a *App) openTop() tea.Cmd {
	if a.opts.Top == nil {
		return nil
	}
	a.screen, a.sel, a.rec.top, a.rec.loading = scrTop, 0, nil, true
	pool, get := a.rec.pool, a.opts.Top
	return func() tea.Msg { lb, err := get(pool); return topMsg{lb, err} }
}

func (a *App) openProfile(handle string, back screen) tea.Cmd {
	if a.opts.Profile == nil {
		return nil
	}
	a.screen, a.sel, a.rec.prof, a.rec.back, a.rec.loading = scrProfile, 0, nil, back, true
	get := a.opts.Profile
	return func() tea.Msg { p, err := get(handle); return profileMsg{p, err} }
}

func (a *App) openReplay(id string, back screen) tea.Cmd {
	if a.opts.Replay == nil {
		return nil
	}
	a.screen, a.rec.rep, a.rec.repBack, a.rec.loading = scrReplay, nil, back, true
	get := a.opts.Replay
	return func() tea.Msg { r, err := get(id); return replayMsg{r, err} }
}

// recordMsg folds a fetched record in; ok is false for other messages.
func (a *App) recordMsg(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case topMsg:
		a.rec.loading = false
		if msg.err != nil {
			a.flash = clean(msg.err.Error())
			return true
		}
		lb := msg.lb
		for i := range lb.Rows {
			lb.Rows[i].Handle = clean(lb.Rows[i].Handle)
		}
		a.rec.top = &lb
	case profileMsg:
		a.rec.loading = false
		if msg.err != nil {
			a.flash = clean(msg.err.Error())
			a.screen = a.rec.back
			return true
		}
		p := msg.p
		for i := range p.Recent {
			p.Recent[i].Opponent = clean(p.Recent[i].Opponent)
		}
		a.rec.prof = &p
	case replayMsg:
		a.rec.loading = false
		if msg.err != nil {
			a.flash = clean(msg.err.Error())
			a.screen = a.rec.repBack
			return true
		}
		r := msg.r
		for p := range 2 {
			r.Seats[p].Label = clean(r.Seats[p].Label)
		}
		a.rec.rep, a.rec.step = &r, 0
	default:
		return false
	}
	return true
}

func (a *App) recordKey(k string) tea.Cmd {
	switch a.screen {
	case scrTop:
		n := 0
		if a.rec.top != nil {
			n = len(a.rec.top.Rows)
		}
		switch k {
		case "esc":
			a.screen, a.sel = scrMenu, 0
		case "tab":
			a.rec.pool = map[string]string{"classic": "salvo", "salvo": "classic"}[a.rec.pool]
			return a.openTop()
		case "up", "k":
			a.sel = max(0, a.sel-1)
		case "down", "j":
			a.sel = min(max(0, n-1), a.sel+1)
		case "enter", "space":
			if a.sel < n {
				return a.openProfile(a.rec.top.Rows[a.sel].Handle, scrTop)
			}
		}
	case scrProfile:
		n := 0
		if a.rec.prof != nil {
			n = len(a.rec.prof.Recent)
		}
		switch k {
		case "esc":
			a.screen, a.sel = a.rec.back, 0
		case "tab":
			a.rec.pool = map[string]string{"classic": "salvo", "salvo": "classic"}[a.rec.pool]
		case "up", "k":
			a.sel = max(0, a.sel-1)
		case "down", "j":
			a.sel = min(max(0, n-1), a.sel+1)
		case "enter", "space":
			if a.sel < n {
				return a.openReplay(a.rec.prof.Recent[a.sel].ID, scrProfile)
			}
		}
	case scrReplay:
		n := 0
		if a.rec.rep != nil {
			n = len(a.rec.rep.Volleys)
		}
		switch k {
		case "esc":
			a.screen = a.rec.repBack
		case "left", "h":
			a.rec.step = max(0, a.rec.step-1)
		case "right", "l", "space":
			a.rec.step = min(n, a.rec.step+1)
		case "home", "g":
			a.rec.step = 0
		case "end", "G":
			a.rec.step = n
		}
	}
	return nil
}

// ---- views ----

func (a *App) topView(w int) block {
	t := a.theme
	title := design.Copy.TopTitle(strings.ToUpper(a.rec.pool[:1]) + a.rec.pool[1:])
	lb := a.rec.top
	if lb == nil {
		return indent(2, t.panel(title, []string{"", " " + t.Fg(design.Mist).Render("…"), ""}, w-4))
	}
	if len(lb.Rows) == 0 {
		return indent(2, t.panel(title, []string{"", " " + t.Fg(design.Mist).Render(design.Copy.TopEmpty()), ""}, w-4))
	}
	const visible = 14
	first := max(0, min(a.sel-visible/2, len(lb.Rows)-visible))
	lines := []string{t.Fg(design.Mist).Render(design.Copy.TopColumns())}
	for i, r := range lb.Rows[first:min(len(lb.Rows), first+visible)] {
		row := fmt.Sprintf("%3d  %-18s %6d %6d %6d", r.Rank, r.Handle, r.Rating, r.Wins, r.Losses)
		switch {
		case first+i == a.sel:
			lines = append(lines, t.Fg(design.Sonar).Render(t.Set.Glyphs.Pointer)+t.Fg(design.Sonar).Render(row))
		case !a.me.Guest && r.Handle == a.me.Label:
			lines = append(lines, " "+t.Fg(design.Foam).Bold(true).Render(row))
		default:
			lines = append(lines, " "+t.Fg(design.Foam).Render(row))
		}
	}
	lines = append(lines, "", " "+t.Fg(design.Mist).Render(design.Copy.TopPools()))
	return indent(2, t.panel(title, lines, w-4))
}

func (a *App) profileView(w int) block {
	t := a.theme
	p := a.rec.prof
	if p == nil {
		return indent(2, t.panel("…", []string{"", ""}, w-4))
	}
	const leftW = 47
	var stats []string
	var graph []proto.RatingPoint
	for _, ps := range p.Pools {
		r := strconv.Itoa(ps.Rating)
		if ps.Provisional {
			r += "?"
		}
		line := fmt.Sprintf("%-8s %-6s %3dW %3dL", ps.Pool, r, ps.Wins, ps.Losses)
		if ps.Rank > 0 {
			line += "  #" + strconv.Itoa(ps.Rank)
		}
		col := design.Mist
		if ps.Pool == a.rec.pool {
			col, graph = design.Foam, ps.History
		}
		stats = append(stats, " "+t.Fg(col).Render(line))
	}
	if len(stats) == 0 {
		stats = append(stats, " "+t.Fg(design.Mist).Render(design.Copy.ProfileUnrated()))
	}
	if len(graph) > 1 {
		stats = append(stats, " "+t.Fg(design.Sonar).Render(t.sparkline(graph, leftW-4)))
	}
	if p.Games > 0 {
		stats = append(stats, " "+t.Fg(design.Mist).Render(design.Copy.ProfileGames(
			strconv.Itoa(p.Games), strconv.Itoa(p.Accuracy), strconv.FormatFloat(p.ShotsToWin, 'f', 1, 64))))
	} else {
		stats = append(stats, " "+t.Fg(design.Mist).Render(design.Copy.ProfileNoGames()))
	}
	head := t.panel(p.Handle, stats, leftW)
	heat := beside(1,
		t.panel(design.Copy.ProfileFirstShots(), t.heatLines(p.FirstShots, design.Flare), 23),
		t.panel(design.Copy.ProfilePlacement(), t.heatLines(p.Placement, design.Sonar), 23))
	rightW := w - 4 - leftW - 1
	var recent []string
	for i, g := range p.Recent[:min(len(p.Recent), 16)] {
		mark, col := "·", design.Mist
		switch g.Result {
		case "win":
			mark, col = "▲", design.Sonar
		case "loss":
			mark, col = "▼", design.Flare
		}
		if t.isASCII() {
			mark = map[string]string{"▲": "+", "▼": "-", "·": "."}[mark]
		}
		delta := ""
		if g.Rated && g.Delta != 0 {
			delta = fmt.Sprintf("%+d", g.Delta)
		}
		line := fmt.Sprintf("%s %-14s %4s %s", mark, fit(g.Opponent, 14), delta, g.Pool[:1])
		if i == a.sel {
			recent = append(recent, t.Fg(design.Sonar).Render(t.Set.Glyphs.Pointer+line))
		} else {
			recent = append(recent, " "+t.Fg(col).Render(line))
		}
	}
	right := t.panel(design.Copy.ProfileRecent(), recent, rightW)
	return indent(2, beside(1, below(head, heat), right))
}

func (a *App) replayView(w int) block {
	t := a.theme
	r := a.rec.rep
	if r == nil {
		return indent(2, t.panel(design.Copy.ReplayTitle(), []string{"", " …", ""}, w-4))
	}
	snap := proto.MatchSnapshot{
		Match: r.Match, Mode: r.Mode, TC: r.TC, Rated: r.Rated, Seats: r.Seats, You: -1, Phase: "battle", Turn: -1,
		Result: &r.Result,
	}
	for _, v := range r.Volleys[:a.rec.step] {
		snap.Boards[1-v.Player].Shots = append(snap.Boards[1-v.Player].Shots, v.Shots...)
	}
	m := &matchView{}
	m.reset(snap, a.now())
	left := m.boardPanel(t, 0, design.Copy.BoardNamed(r.Seats[0].Label), -1, false)
	right := m.boardPanel(t, 1, design.Copy.BoardNamed(r.Seats[1].Label), -1, false)
	side := []string{"", " " + t.Fg(design.Foam).Render(design.Copy.ReplayStep(strconv.Itoa(a.rec.step), strconv.Itoa(len(r.Volleys))))}
	if a.rec.step == 0 {
		side = append(side, " "+t.Fg(design.Mist).Render(design.Copy.ReplayDeployed()))
	} else {
		v := r.Volleys[a.rec.step-1]
		side = append(side, " "+t.Fg(design.Mist).Render(fit(r.Seats[v.Player].Label, 20)))
		for _, sh := range v.Shots[:min(len(v.Shots), 5)] {
			col := map[string]design.Color{"miss": design.Spray, "hit": design.Flare, "sunk": design.Ember}[sh.Result]
			side = append(side, "  "+t.Fg(col).Render(sh.Cell+" "+sh.Result))
		}
	}
	if a.rec.step == len(r.Volleys) {
		winner := design.Copy.EndOver()
		if r.Result.Winner >= 0 {
			winner = design.Copy.EndWonBy(r.Seats[r.Result.Winner].Label)
		}
		side = append(side, "", " "+t.Fg(design.Sonar).Render(fit(winner, 22)), " "+t.Fg(design.Mist).Render(reasonText(r.Result.Reason)))
	}
	panel := t.panel(design.Copy.ReplayTitle(), side, max(22, w-left.w-right.w-4))
	return indent(1, beside(1, left, right, panel))
}

// heatLines draws 100 counts as a 10×10 grid of shades, two columns a cell.
func (t Theme) heatLines(counts []int, c design.Color) []string {
	shades := []string{"░", "▒", "▓", "█"}
	if t.isASCII() {
		shades = []string{".", ":", "+", "#"}
	}
	top := 0
	for _, n := range counts {
		top = max(top, n)
	}
	lines := make([]string, game.Size)
	for r := range game.Size {
		var b strings.Builder
		b.WriteString(" ")
		for col := range game.Size {
			n := 0
			if i := r*game.Size + col; i < len(counts) {
				n = counts[i]
			}
			if n == 0 {
				b.WriteString(t.Fg(design.Swell).Render("· "))
				continue
			}
			s := shades[min(3, (n*4-1)/top)]
			b.WriteString(t.Fg(c).Render(s + s))
		}
		lines[r] = b.String()
	}
	return lines
}

// sparkline draws ratings as one row of braille, two points a character
// (ASCII: one point a character).
func (t Theme) sparkline(pts []proto.RatingPoint, w int) string {
	per := 2
	if t.isASCII() {
		per = 1
	}
	pts = pts[max(0, len(pts)-w*per):]
	lo, hi := math.MaxInt, math.MinInt
	for _, p := range pts {
		lo, hi = min(lo, p.Rating), max(hi, p.Rating)
	}
	level := func(i int) int { // 1..4
		if hi == lo {
			return 2
		}
		return 1 + (pts[i].Rating-lo)*3/(hi-lo)
	}
	var b strings.Builder
	if per == 1 {
		for i := range pts {
			b.WriteString([]string{"_", ".", "-", "'"}[level(i)-1])
		}
		return b.String()
	}
	left := []rune{0x40, 0x04, 0x02, 0x01} // braille dots 7, 3, 2, 1: bottom up
	right := []rune{0x80, 0x20, 0x10, 0x08}
	for i := 0; i < len(pts); i += 2 {
		r := rune(0x2800)
		for h := range level(i) {
			r |= left[h]
		}
		if i+1 < len(pts) {
			for h := range level(i + 1) {
				r |= right[h]
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
