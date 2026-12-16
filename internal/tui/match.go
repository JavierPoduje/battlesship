package tui

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// matchView is this client's picture of one match, built only from the
// snapshot and events the server sent, exactly as the web client builds it.
type matchView struct {
	s       proto.MatchSnapshot
	shots   [2]map[game.Cell]string // board p: cell → miss | hit | sunk
	sunk    [2][]game.Ship
	own     *game.Layout
	clockAt time.Time // local time the clock in s was received
	msg     string    // the message line

	// placement input
	placing   []game.Ship
	cursor    game.Cell
	dir       game.Dir
	submitted bool

	// battle input
	aim           game.Cell
	targets       []game.Cell
	confirmResign bool

	verified [2]int // 0 unknown, 1 verified, -1 failed
	ended    time.Time

	heat  []int // spectators of Kraken: its odds per cell, 0–99
	emote struct {
		player int
		text   string
		at     time.Time
	}
}

// emoteFor is how long an emote stays on the message line.
const emoteFor = 4 * time.Second

func newMatchView(s proto.MatchSnapshot, now time.Time) *matchView {
	m := &matchView{aim: game.At(4, 4), cursor: game.At(0, 0)}
	m.reset(s, now)
	return m
}

func (m *matchView) reset(s proto.MatchSnapshot, now time.Time) {
	m.s, m.clockAt, m.heat = s, now, s.Heat
	m.shots = [2]map[game.Cell]string{{}, {}}
	m.sunk = [2][]game.Ship{}
	for p := range 2 {
		m.addShots(p, s.Boards[p].Shots)
		for _, w := range s.Boards[p].Sunk {
			if ship, ok := proto.ToShip(w); ok {
				m.sunk[p] = append(m.sunk[p], ship)
			}
		}
	}
	if len(s.Own) > 0 {
		if l, err := proto.ToLayout(s.Own); err == nil {
			m.own = &l
		}
	}
	if s.You >= 0 && s.Placed[s.You] {
		m.submitted = true
	}
	if s.Result != nil {
		m.verify()
	}
}

func (m *matchView) addShots(board int, shots []proto.Shot) {
	for _, sh := range shots {
		c, err := game.ParseCell(sh.Cell)
		if err != nil {
			continue
		}
		m.shots[board][c] = sh.Result
		if sh.Sunk != nil {
			if ship, ok := proto.ToShip(*sh.Sunk); ok {
				m.sunk[board] = append(m.sunk[board], ship)
			}
		}
	}
}

func (m *matchView) me() int { return m.s.You }

// opp is the board the viewer attacks (seat 1 for spectators).
func (m *matchView) opp() int {
	if m.s.You < 0 {
		return 1
	}
	return 1 - m.s.You
}

// mine is the viewer's own board (seat 0 for spectators).
func (m *matchView) mine() int {
	if m.s.You < 0 {
		return 0
	}
	return m.s.You
}

func (m *matchView) apply(e proto.MatchEvent, now time.Time) {
	setClock := func() {
		if e.Clock != nil {
			m.s.Clock, m.clockAt = *e.Clock, now
		}
	}
	switch e.Kind {
	case "placed":
		m.s.Placed[e.Player] = true
		if e.Player == m.me() {
			m.submitted = true
			if l, err := proto.ToLayout(e.Layout); err == nil {
				m.own = &l
			}
		}
	case "battle_started":
		m.s.Phase, m.s.Turn, m.s.Volley = "battle", e.Turn, e.Volley
		if e.Commits != nil {
			m.s.Commits = *e.Commits
		}
		setClock()
		m.msg = m.turnLine()
	case "volley":
		m.addShots(1-e.Player, e.Shots)
		m.s.Turn, m.s.Volley = e.Turn, e.Volley
		setClock()
		m.targets = nil
		m.msg = m.shotLine(e)
		m.heat = e.Heat
	case "emote":
		m.emote.player, m.emote.text, m.emote.at = e.Player, e.Emote, now
	case "suspended":
		setClock()
		m.msg = design.Copy.ConnRestarting()
	case "resumed":
		setClock()
		m.msg = m.turnLine()
	case "controller":
		if e.Controller != nil {
			m.s.Controller = *e.Controller
			m.msg = ""
			if !m.s.Controller {
				m.msg = design.Copy.MatchReadOnly()
			}
		}
	case "presence":
		if e.Online != nil {
			m.s.Online = *e.Online
			if o := m.opp(); m.me() >= 0 && !m.s.Online[o] && m.s.Phase != "finished" {
				m.msg = design.Copy.ConnOpponentLeft(m.s.Seats[o].Label, clockText(m.left(o, now)))
			}
		}
	case "finished":
		m.heat = nil
		m.s.Phase, m.s.Result = "finished", e.Result
		setClock()
		m.ended = now
		m.confirmResign = false
		m.verify()
		m.msg = ""
	}
}

// verify recomputes each revealed fleet's commitment, as ADR 0003 promises.
func (m *matchView) verify() {
	r := m.s.Result
	for p := range 2 {
		if r == nil || len(r.Reveal[p].Layout) == 0 || m.s.Commits[p] == "" {
			continue
		}
		l, err1 := proto.ToLayout(r.Reveal[p].Layout)
		salt, err2 := hex.DecodeString(r.Reveal[p].Salt)
		var s32 [32]byte
		if err1 != nil || err2 != nil || len(salt) != 32 {
			m.verified[p] = -1
			continue
		}
		copy(s32[:], salt)
		h := game.Commit(l, s32)
		if hex.EncodeToString(h[:]) == m.s.Commits[p] {
			m.verified[p] = 1
		} else {
			m.verified[p] = -1
		}
	}
}

// left is player p's remaining time now, counting down locally from the
// last clock the server sent.
func (m *matchView) left(p int, now time.Time) time.Duration {
	d := time.Duration(m.s.Clock.Left[p]) * time.Millisecond
	if m.s.Clock.Running == p && m.s.Phase == "battle" {
		d -= now.Sub(m.clockAt)
	}
	return max(d, 0)
}

func clockText(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func (m *matchView) turnLine() string {
	if m.me() < 0 || m.s.Phase != "battle" {
		return ""
	}
	if m.s.Turn == m.me() {
		return design.Copy.TurnYours()
	}
	return design.Copy.TurnTheirs(m.s.Seats[m.opp()].Label)
}

func shipName(k game.Kind) string {
	return [...]func() string{
		design.Copy.ShipCarrier, design.Copy.ShipDreadnought, design.Copy.ShipCruiser,
		design.Copy.ShipSubmarine, design.Copy.ShipDestroyer,
	}[k]()
}

// shotLine is the message line after a volley.
func (m *matchView) shotLine(e proto.MatchEvent) string {
	if len(e.Shots) == 0 {
		return m.turnLine()
	}
	sh := e.Shots[len(e.Shots)-1]
	for _, s := range e.Shots { // a sinking outranks a hit outranks a miss
		if s.Result == "sunk" || (s.Result == "hit" && sh.Result == "miss") {
			sh = s
		}
	}
	mineFired := e.Player == m.me() || (m.me() < 0 && e.Player == 0)
	ship := ""
	if sh.Sunk != nil {
		if s, ok := proto.ToShip(*sh.Sunk); ok {
			ship = shipName(s.Kind)
		}
	}
	if mineFired {
		switch sh.Result {
		case "sunk":
			return design.Copy.ShotSunk(sh.Cell, ship)
		case "hit":
			return design.Copy.ShotHit(sh.Cell)
		}
		return design.Copy.ShotMiss(sh.Cell)
	}
	switch sh.Result {
	case "sunk":
		return design.Copy.ShotIncomingSunk(ship)
	case "hit":
		if c, err := game.ParseCell(sh.Cell); err == nil && m.own != nil {
			for _, s := range m.own {
				cells, _ := s.Cells()
				for _, x := range cells {
					if x == c {
						return design.Copy.ShotIncomingHit(shipName(s.Kind), sh.Cell)
					}
				}
			}
		}
		return design.Copy.ShotIncomingHit("ship", sh.Cell)
	}
	return design.Copy.ShotIncomingMiss(sh.Cell)
}

// ---- input ----

// key handles a key in the match screen and returns what to send, if
// anything.
func (m *matchView) key(k string) (send proto.Message, leave bool) {
	if n := int(k[0] - '1'); len(k) == 1 && n >= 0 && n < len(proto.Emotes) && m.me() >= 0 && !m.confirmResign {
		return proto.Emote{Emote: proto.Emotes[n]}, false
	}
	if m.s.Phase == "finished" {
		return nil, k == "esc" || k == "enter" || k == "n"
	}
	if !m.s.Controller || m.me() < 0 {
		return nil, k == "esc" && m.me() < 0
	}
	if m.confirmResign {
		m.confirmResign = false
		if k == "y" {
			return proto.Resign{}, false
		}
		return nil, false
	}
	switch m.s.Phase {
	case "placement":
		return m.placeKey(k), false
	case "battle":
		return m.battleKey(k), false
	}
	return nil, false
}

func move(c game.Cell, k string) game.Cell {
	r, col := c.Row(), c.Col()
	switch k {
	case "up", "k":
		r = max(r-1, 0)
	case "down", "j":
		r = min(r+1, game.Size-1)
	case "left", "h":
		col = max(col-1, 0)
	case "right", "l":
		col = min(col+1, game.Size-1)
	}
	return game.At(r, col)
}

// ghost is the ship being placed at the cursor, and whether it fits.
func (m *matchView) ghost() (game.Ship, bool) {
	k := game.Kind(len(m.placing))
	s := game.Ship{Kind: k, Bow: m.cursor, Dir: m.dir}
	cells, ok := s.Cells()
	if !ok {
		return s, false
	}
	for _, p := range m.placing {
		pc, _ := p.Cells()
		for _, a := range pc {
			for _, b := range cells {
				if a == b {
					return s, false
				}
			}
		}
	}
	return s, true
}

func (m *matchView) placeKey(k string) proto.Message {
	if m.submitted {
		return nil
	}
	switch k {
	case "up", "down", "left", "right", "h", "j", "k", "l":
		m.cursor = move(m.cursor, k)
	case "r":
		m.dir = 1 - m.dir
	case "a":
		return proto.PlaceSubmit{}
	case "backspace":
		if n := len(m.placing); n > 0 {
			m.cursor, m.dir = m.placing[n-1].Bow, m.placing[n-1].Dir
			m.placing = m.placing[:n-1]
		}
	case "enter", "space":
		return m.placeHere()
	}
	return nil
}

func (m *matchView) placeHere() proto.Message {
	s, ok := m.ghost()
	if !ok {
		return nil
	}
	m.placing = append(m.placing, s)
	if len(m.placing) < game.NumKinds {
		return nil
	}
	var l game.Layout
	copy(l[:], m.placing)
	return proto.PlaceSubmit{Layout: proto.FromLayout(l)}
}

func (m *matchView) myTurn() bool {
	return m.s.Phase == "battle" && m.me() >= 0 && m.s.Turn == m.me() && m.s.Controller
}

func (m *matchView) battleKey(k string) proto.Message {
	switch k {
	case "up", "down", "left", "right", "h", "j", "k", "l":
		m.aim = move(m.aim, k)
	case "r":
		m.confirmResign = true
	case "backspace":
		if n := len(m.targets); n > 0 {
			m.targets = m.targets[:n-1]
		}
	case "enter", "space":
		return m.fireAt(m.aim)
	}
	return nil
}

// fireAt adds a target; once the volley is complete it is fired.
func (m *matchView) fireAt(c game.Cell) proto.Message {
	if !m.myTurn() {
		return nil
	}
	if _, shot := m.shots[m.opp()][c]; shot {
		return nil
	}
	for i, t := range m.targets {
		if t == c { // a second press on a target removes it
			m.targets = append(m.targets[:i], m.targets[i+1:]...)
			return nil
		}
	}
	m.targets = append(m.targets, c)
	if len(m.targets) < m.s.Volley {
		return nil
	}
	cells := make([]string, len(m.targets))
	for i, t := range m.targets {
		cells[i] = t.String()
	}
	m.targets = nil
	return proto.Fire{Cells: cells}
}

// click handles a mouse click on a board cell.
func (m *matchView) click(board int, c game.Cell, right bool) proto.Message {
	if !m.s.Controller || m.me() < 0 {
		return nil
	}
	switch {
	case m.s.Phase == "placement" && board == m.mine() && !m.submitted:
		if right {
			m.dir = 1 - m.dir
			return nil
		}
		m.cursor = c
		return m.placeHere()
	case m.s.Phase == "battle" && board == m.opp():
		m.aim = c
		return m.fireAt(c)
	}
	return nil
}

// ---- rendering ----

// cellFn says how one cell looks.
type cellFn func(c game.Cell) (glyph string, col design.Color)

// boardLines draws the grid with coordinates. The cursor, if any, is drawn
// as brackets in the gaps around its cell.
func (t Theme) boardLines(f cellFn, cursor int, big bool) []string {
	g := t.Set.Glyphs
	label := t.Fg(design.Mist)
	accent := t.Fg(design.Sonar)
	unit := func(glyph string) string {
		if big {
			return " " + glyph + " "
		}
		return glyph
	}
	var head strings.Builder
	head.WriteString("  ")
	for x := range game.Size {
		head.WriteString(" " + unit(string(rune('A'+x))))
	}
	lines := []string{label.Render(head.String() + " ")}
	for y := range game.Size {
		var b strings.Builder
		b.WriteString(label.Render(padLeft(strconv.Itoa(y+1), 2)))
		for x := range game.Size {
			c := game.At(y, x)
			switch {
			case cursor == int(c):
				b.WriteString(accent.Render(g.CursorOpen))
			case x > 0 && cursor == int(game.At(y, x-1)):
				b.WriteString(accent.Render(g.CursorClose))
			default:
				b.WriteString(" ")
			}
			glyph, col := f(c)
			b.WriteString(t.Fg(col).Render(unit(glyph)))
		}
		if cursor == int(game.At(y, game.Size-1)) {
			b.WriteString(accent.Render(g.CursorClose))
		} else {
			b.WriteString(" ")
		}
		lines = append(lines, b.String())
		if big && y < game.Size-1 {
			lines = append(lines, "")
		}
	}
	return lines
}

// boardGeom is where a board's cells are inside its panel block.
type boardGeom struct {
	unit, rowH int
}

func geom(big bool) boardGeom {
	if big {
		return boardGeom{unit: 4, rowH: 2}
	}
	return boardGeom{unit: 2, rowH: 1}
}

// cellAt maps a position inside a board panel to a cell.
func (g boardGeom) cellAt(x, y int) (game.Cell, bool) {
	// panel border (1) + row label (2), then units of sep + glyph.
	col := (x - 3) / g.unit
	row := (y - 2) / g.rowH
	if x < 3 || y < 2 || (y-2)%g.rowH != 0 || col >= game.Size || row >= game.Size {
		return 0, false
	}
	return game.At(row, col), true
}

// boardCells is how board p looks to this viewer.
func (m *matchView) boardCells(t Theme, p int) cellFn {
	g := t.Set.Glyphs
	var ships [game.Cells]int8 // 0 none, 1 own ship, 2 revealed enemy ship, 3 ghost ok, 4 ghost bad, 5 target
	mark := func(s game.Ship, v int8) {
		cells, _ := s.Cells()
		for _, c := range cells {
			if c.Valid() {
				ships[c] = v
			}
		}
	}
	switch {
	case p == m.me() && m.s.Phase == "placement" && !m.submitted:
		for _, s := range m.placing {
			mark(s, 1)
		}
		if m.s.Controller && len(m.placing) < game.NumKinds {
			s, ok := m.ghost()
			cells, _ := game.Ship{Kind: s.Kind, Bow: s.Bow, Dir: s.Dir}.Cells()
			if cells == nil { // off the board: show what fits
				r, c := s.Bow.Row(), s.Bow.Col()
				for i := range s.Kind.Len() {
					rr, cc := r, c+i
					if s.Dir == game.Vertical {
						rr, cc = r+i, c
					}
					if rr < game.Size && cc < game.Size {
						cells = append(cells, game.At(rr, cc))
					}
				}
			}
			v := int8(3)
			if !ok {
				v = 4
			}
			for _, c := range cells {
				ships[c] = v
			}
		}
	case p == m.me() && m.own != nil:
		for _, s := range m.own {
			mark(s, 1)
		}
	case m.s.Result != nil && len(m.s.Result.Reveal[p].Layout) > 0:
		if l, err := proto.ToLayout(m.s.Result.Reveal[p].Layout); err == nil {
			for _, s := range l {
				mark(s, 2)
			}
		}
	}
	if p == m.opp() && m.myTurn() {
		for _, c := range m.targets {
			ships[c] = 5
		}
	}
	sunk := map[game.Cell]bool{}
	for _, s := range m.sunk[p] {
		cells, _ := s.Cells()
		for _, c := range cells {
			sunk[c] = true
		}
	}
	return func(c game.Cell) (string, design.Color) {
		switch {
		case sunk[c]:
			return g.Sunk, design.Ember
		case m.shots[p][c] == "hit" || m.shots[p][c] == "sunk":
			return g.Hit, design.Flare
		case m.shots[p][c] == "miss":
			return g.Miss, design.Spray
		}
		switch ships[c] {
		case 1:
			return g.Ship, design.Foam
		case 2:
			return g.Ship, design.Mist
		case 3:
			return g.Ship, design.Sonar
		case 4:
			return g.Ship, design.Flare
		case 5:
			return g.Splash3, design.Sonar
		}
		if p == m.heatBoard() {
			return g.Water, heatColor(m.heat[c])
		}
		return g.Water, design.Swell
	}
}

// heatBoard is the board Kraken attacks when the server shades it, else -1.
func (m *matchView) heatBoard() int {
	if len(m.heat) != game.Cells {
		return -1
	}
	for k, s := range m.s.Seats {
		if s.Client == "bot" && s.Label == "kraken" {
			return 1 - k
		}
	}
	return -1
}

// heatColor shades water by Kraken's odds: the likelier, the brighter.
func heatColor(h int) design.Color {
	switch {
	case h >= 70:
		return design.Sonar
	case h >= 40:
		return design.Spray
	case h >= 15:
		return design.Mist
	}
	return design.Swell
}

// boardPanel draws board p with its title; cursor is -1 for none.
func (m *matchView) boardPanel(t Theme, p int, title string, cursor int, big bool) block {
	lines := t.boardLines(m.boardCells(t, p), cursor, big)
	w := lipgloss.Width(lines[0]) + 2
	return t.panel(title, lines, w)
}

// view renders the match. It returns the canvas and, for mouse input, the
// canvas positions of the two boards' panels.
func (m *matchView) view(t Theme, w int, now time.Time, big bool) (block, [2][2]int, boardGeom) {
	gm := geom(big)
	mine, opp := m.mine(), m.opp()
	var origins [2][2]int // board p → (x, y) of its panel in the canvas
	var left, right, side block

	title := func(p int) string {
		if m.me() < 0 {
			return design.Copy.BoardNamed(m.s.Seats[p].Label)
		}
		if p == mine {
			return design.Copy.BoardYours()
		}
		if m.s.Phase == "finished" {
			return design.Copy.BoardTheirs()
		}
		return design.Copy.BoardEnemy()
	}

	switch m.s.Phase {
	case "placement":
		left = m.boardPanel(t, mine, title(mine), -1, big) // the ghost ship is the cursor
		right = m.placementSide(t, w-left.w-3, now)
		origins[mine] = [2]int{1, 1}
		canvas := below(text(w, ""), beside(2, indent(1, left), right))
		return m.withLines(t, w, canvas, now), origins, gm
	default:
		cursor := -1
		if m.myTurn() {
			cursor = int(m.aim)
		}
		left = m.boardPanel(t, mine, title(mine), -1, big)
		right = m.boardPanel(t, opp, title(opp), cursor, big)
		side = m.sidePanel(t, max(22, w-left.w-right.w-4), now)
		origins[mine] = [2]int{1, 0}
		origins[opp] = [2]int{1 + left.w + 1, 0}
		canvas := indent(1, beside(1, left, right, side))
		return m.withLines(t, w, canvas, now), origins, gm
	}
}

// withLines adds the message line under the boards.
func (m *matchView) withLines(t Theme, w int, canvas block, now time.Time) block {
	line := m.msg
	switch {
	case m.confirmResign:
		line = design.Copy.MatchResignConfirm()
	case m.s.Phase == "battle" && m.myTurn() && m.s.Volley > 1:
		line = design.Copy.MatchSalvoTargets(strconv.Itoa(len(m.targets)), strconv.Itoa(m.s.Volley))
	case m.emote.text != "" && now.Sub(m.emote.at) < emoteFor:
		line = design.Copy.EmoteSaid(m.s.Seats[m.emote.player].Label, m.emote.text)
	case line == "":
		line = m.turnLine()
	}
	out := t.Fg(design.Foam).Render(line)
	if line != "" {
		out = "  " + t.Fg(design.Sonar).Render(t.Set.Glyphs.Pointer) + " " + out
	}
	if m.s.Phase == "finished" && !m.s.Exhibition { // the exhibition is never saved, so it has no replay
		out = "  " + t.Fg(design.Mist).Render(design.Copy.EndReplay(m.s.Match))
	} else if p := m.heatBoard(); p >= 0 {
		return below(canvas, text(w, out, "  "+t.Fg(design.Mist).Render(design.Copy.LiveHeatShort(m.s.Seats[p].Label))))
	}
	return below(canvas, text(w, out))
}

func (m *matchView) placementSide(t Theme, w int, now time.Time) block {
	var fleet []string
	g := t.Set.Glyphs
	for k := range game.Kind(game.NumKinds) {
		pointer, status := "  ", ""
		switch {
		case m.submitted:
			status = t.Fg(design.Sonar).Render(g.Verified)
		case int(k) == len(m.placing):
			pointer = t.Fg(design.Sonar).Render(g.Pointer) + " "
			status = t.Fg(design.Sonar).Render(design.Copy.PlacementPlacing())
		case int(k) < len(m.placing):
			status = t.Fg(design.Sonar).Render(g.Verified)
		}
		ships := strings.TrimSpace(strings.Repeat(g.Ship+" ", k.Len()))
		fleet = append(fleet, " "+pointer+fit(shipName(k), 12)+" "+fit(t.Fg(design.Foam).Render(ships), 12)+status)
	}
	o := m.opp()
	enemy := design.Copy.PlacementDeploying()
	if m.s.Placed[o] {
		enemy = t.Set.Glyphs.Verified + " " + design.Copy.PlacementDeployed()
	}
	hint := design.Copy.PlacementHint()
	if m.submitted {
		hint = design.Copy.PlacementReady()
	}
	body := []string{
		" " + seatLine(t, m.s.Seats[o]) + "   " + t.Fg(design.Mist).Render(enemy),
		"",
	}
	for _, l := range wrap(hint, w-4) {
		body = append(body, " "+t.Fg(design.Foam).Render(l))
	}
	for len(body) < 7 {
		body = append(body, "")
	}
	return t.panels(w, section{design.Copy.BoardYourFleet(), fleet}, section{design.Copy.PlacementEnemy(), body})
}

func seatLine(t Theme, s proto.Seat) string {
	out := t.Fg(design.Foam).Render(s.Label)
	if s.Rating > 0 {
		out += " " + t.Fg(design.Mist).Render(strconv.Itoa(s.Rating))
	}
	return out
}

// sidePanel shows the players, clocks and the enemy fleet (or the result).
func (m *matchView) sidePanel(t Theme, w int, now time.Time) block {
	g := t.Set.Glyphs
	if m.s.Phase == "finished" {
		return m.resultPanel(t, w)
	}
	var players []string
	for _, p := range []int{m.mine(), m.opp()} {
		pointer := "  "
		if m.s.Turn == p && m.s.Phase == "battle" {
			pointer = t.Fg(design.Sonar).Render(g.Pointer) + " "
		}
		left := m.left(p, now)
		col := design.Mist
		if m.s.Clock.Running == p {
			col = design.Sonar
			if left < 10*time.Second {
				col = design.Flare
			}
		}
		name := m.s.Seats[p].Label
		if !m.s.Online[p] && m.s.Seats[p].Client != "bot" {
			name += " " + t.Fg(design.Mist).Render("(away)")
		}
		players = append(players,
			" "+pointer+fit(t.Fg(design.Foam).Render(name), w-10)+t.Fg(design.Mist).Render(ratingText(m.s.Seats[p])),
			"   "+t.Fg(col).Render(g.Clock+" "+clockText(left)),
		)
		if len(players) == 2 {
			players = append(players, "")
		}
	}
	if m.s.Viewers > 0 {
		players = append(players, " "+t.Fg(design.Mist).Render(design.Copy.MatchWatching(strconv.Itoa(m.s.Viewers))))
	}
	sunk := map[game.Kind]bool{}
	for _, s := range m.sunk[m.opp()] {
		sunk[s.Kind] = true
	}
	var fleet []string
	for k := range game.Kind(game.NumKinds) {
		ships := t.Fg(design.Foam).Render(strings.Repeat(g.Ship, k.Len()))
		if sunk[k] {
			ships = t.Fg(design.Ember).Render(strings.Repeat(g.Sunk, k.Len())) + " " + t.Fg(design.Mist).Render(design.Copy.ShipSunk())
		}
		fleet = append(fleet, " "+fit(shipName(k), 12)+ships)
	}
	return t.panels(w, section{"", players}, section{design.Copy.BoardTheirFleet(), fleet})
}

func ratingText(s proto.Seat) string {
	if s.Rating == 0 {
		return ""
	}
	return strconv.Itoa(s.Rating)
}

func (m *matchView) resultPanel(t Theme, w int) block {
	r := m.s.Result
	g := t.Set.Glyphs
	title, line := design.Copy.EndOver(), ""
	switch {
	case r.Winner < 0:
		line = design.Copy.EndReasonAbort()
	case m.me() < 0:
		title, line = design.Copy.EndOver(), design.Copy.EndWonBy(m.s.Seats[r.Winner].Label)
	case r.Winner == m.me():
		title, line = design.Copy.EndVictory(), design.Copy.EndWin()
	default:
		title, line = design.Copy.EndDefeat(), design.Copy.EndLoss()
	}
	var body []string
	for _, l := range wrap(line, w-4) {
		body = append(body, " "+t.Fg(design.Foam).Render(l))
	}
	body = append(body, " "+t.Fg(design.Mist).Render(reasonText(r.Reason)), "")
	for _, p := range []int{m.mine(), m.opp()} {
		seat := m.s.Seats[p]
		row := " " + fit(t.Fg(design.Foam).Render(seat.Label), 9)
		switch {
		case r.Rated && seat.Rating > 0:
			d := r.Deltas[p]
			arrow, col := "▲", design.Brass
			if d < 0 {
				arrow, col = "▼", design.Flare
			}
			row += t.Fg(design.Foam).Render(strconv.Itoa(seat.Rating+d)) + " " + t.Fg(col).Render(fmt.Sprintf("%s%d", arrow, abs(d)))
		case !r.Rated:
			row += t.Fg(design.Mist).Render(design.Copy.YouUnrated())
		}
		body = append(body, row)
	}
	if me := m.me(); me >= 0 {
		shots, hits := 0, 0
		for _, res := range m.shots[m.opp()] {
			shots++
			if res != "miss" {
				hits++
			}
		}
		acc := 0
		if shots > 0 {
			acc = 100 * hits / shots
		}
		body = append(body, "",
			" "+fit(t.Fg(design.Mist).Render(design.Copy.EndShots()), 11)+t.Fg(design.Foam).Render(strconv.Itoa(shots)),
			" "+fit(t.Fg(design.Mist).Render(design.Copy.EndAccuracy()), 11)+t.Fg(design.Foam).Render(strconv.Itoa(acc)+"%"),
		)
	}
	ok, bad := true, false
	for p := range 2 {
		if len(r.Reveal[p].Layout) > 0 && m.s.Commits[p] != "" {
			ok = ok && m.verified[p] == 1
			bad = bad || m.verified[p] == -1
		}
	}
	switch {
	case bad:
		body = append(body, "", " "+t.Fg(design.Flare).Render(design.Copy.EndVerifyFailed()))
	case ok && m.s.Commits[0] != "":
		body = append(body, "", " "+t.Fg(design.Sonar).Render(g.Verified+" "+design.Copy.EndVerified()))
	}
	return t.panel(title, body, w)
}

func reasonText(r string) string {
	switch r {
	case "sunk":
		return design.Copy.EndReasonSunk()
	case "resign":
		return design.Copy.EndReasonResign()
	case "timeout":
		return design.Copy.EndReasonTimeout()
	case "abandon":
		return design.Copy.EndReasonAbandon()
	}
	return design.Copy.EndReasonAbort()
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// wrap breaks text into lines of at most w cells, on spaces.
func wrap(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && lipgloss.Width(line+" "+word) > w {
			out = append(out, line)
			line = word
			continue
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// hints for the match screen's footer.
func (m *matchView) hints(t Theme) string {
	switch {
	case m.s.Phase == "finished":
		return t.hints(hint{"n", design.Copy.KeysNewGame()}, hint{"esc", design.Copy.KeysMenu()})
	case m.me() < 0:
		return t.hints(hint{"esc", design.Copy.KeysBack()}, hint{"?", design.Copy.KeysHelp()})
	case !m.s.Controller:
		return t.hints(hint{"?", design.Copy.KeysHelp()}, hint{"q", design.Copy.KeysQuit()})
	case m.s.Phase == "placement" && !m.submitted:
		return t.hints(hint{"←↑→↓", design.Copy.KeysMove()}, hint{"r", design.Copy.KeysRotate()},
			hint{"⏎", design.Copy.KeysPlace()}, hint{"a", design.Copy.KeysAuto()}, hint{"⌫", design.Copy.KeysUndo()},
			hint{"?", design.Copy.KeysHelp()})
	case m.s.Phase == "battle":
		return t.hints(hint{"←↑→↓", design.Copy.KeysAim()}, hint{"⏎", design.Copy.KeysFire()},
			hint{"r", design.Copy.KeysResign()}, hint{"1-5", design.Copy.KeysEmote()}, hint{"?", design.Copy.KeysHelp()})
	}
	return t.hints(hint{"?", design.Copy.KeysHelp()}, hint{"q", design.Copy.KeysQuit()})
}

// headline is the middle of the header: mode, rated, time control.
func (m *matchView) headline() string {
	rated := design.Copy.MatchCasual()
	if m.s.Rated {
		rated = design.Copy.MatchRated()
	}
	return m.s.Mode + " · " + rated + " · " + m.s.TC
}

// tick is the 1 Hz redraw that keeps clocks moving.
type tickMsg time.Time

func secondTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}
