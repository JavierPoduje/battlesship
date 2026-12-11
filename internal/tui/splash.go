package tui

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/JavierPoduje/battlesship/internal/design"
)

// frameInterval paces the sonar animation. 12 fps is smooth enough over SSH
// and cheap: each frame redraws only the cells that changed.
const frameInterval = design.MotionFrameMs * time.Millisecond

type frameMsg time.Time

// Options configure a session; they come from the SSH layer.
type Options struct {
	ASCII bool
	Seed  uint64
}

// Splash is the pre-launch screen: wordmark, tagline and a sonar ping
// rippling across an empty sea.
type Splash struct {
	theme         Theme
	width, height int
	frame         int
	originX       int
	originY       int
	rng           *rand.Rand
	opts          Options
}

// NewSplash builds the splash screen. The seed makes rendering deterministic
// in tests.
func NewSplash(opts Options) *Splash {
	s := &Splash{
		theme: NewTheme(colorprofile.TrueColor, opts.ASCII),
		rng:   rand.New(rand.NewPCG(opts.Seed, opts.Seed^0x5EF2C2)),
		opts:  opts,
	}
	s.newPing()
	return s
}

func (s *Splash) newPing() {
	n := design.LayoutBoardSize
	s.originX, s.originY = s.rng.IntN(n), s.rng.IntN(n)
	s.frame = 0
}

func tick() tea.Cmd {
	return tea.Tick(frameInterval, func(t time.Time) tea.Msg { return frameMsg(t) })
}

// Init starts the animation.
func (s *Splash) Init() tea.Cmd { return tick() }

// Update handles input, resizes and animation frames.
func (s *Splash) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		s.theme = NewTheme(msg.Profile, s.opts.ASCII)
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			return s, tea.Quit
		}
	case frameMsg:
		s.frame++
		if s.frame > design.MotionPingFrames+design.MotionPingRestFrames {
			s.newPing()
		}
		return s, tick()
	}
	return s, nil
}

// View renders the screen, centered, over the abyss background.
func (s *Splash) View() tea.View {
	t := s.theme
	g := t.Set.Glyphs

	var content string
	if s.width > 0 && (s.width < design.LayoutMinCols || s.height < design.LayoutMinRows) {
		content = t.Fg(design.Foam).Render(design.Copy.TermTooSmall(
			strconv.Itoa(design.LayoutMinCols), strconv.Itoa(design.LayoutMinRows),
			strconv.Itoa(s.width), strconv.Itoa(s.height)))
	} else {
		wordmark := t.Fg(design.Sonar).Bold(true).Render(g.Mark+" "+design.Copy.AppName()) +
			"  " + t.Fg(design.Mist).Render(design.Copy.AppTagline())
		footer := t.Fg(design.Sonar).Render("q") + " " + t.Fg(design.Mist).Render(design.Copy.KeysQuit())
		content = lipgloss.JoinVertical(lipgloss.Center,
			wordmark,
			"",
			s.sea(),
			"",
			t.Fg(design.Foam).Render(design.Copy.SplashComingSoon()),
			"",
			footer,
		)
	}

	if s.width > 0 {
		content = lipgloss.Place(s.width, s.height, lipgloss.Center, lipgloss.Center, content)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.BackgroundColor = t.Background()
	v.WindowTitle = design.Copy.AppName()
	return v
}

// sea draws a 10×10 board in a rounded panel with a sonar ring expanding from
// the ping origin. Each cell's glyph and color depend on its distance to the
// ring front, so the ring reads as a wave: bright at the crest, fading behind.
func (s *Splash) sea() string {
	t := s.theme
	g := t.Set.Glyphs
	b := t.Set.Borders
	n := design.LayoutBoardSize

	border := t.Fg(design.Grid)
	label := t.Fg(design.Mist)

	var rows []string
	header := "   "
	for x := range n {
		header += string(rune('A'+x)) + " "
	}
	rows = append(rows, label.Render(strings.TrimRight(header, " ")))
	for y := range n {
		var line strings.Builder
		line.WriteString(label.Render(padLeft(strconv.Itoa(y+1), 2) + " "))
		for x := range n {
			glyph, c := g.Water, design.Swell
			switch SonarLevel(x, y, s.originX, s.originY, s.frame) {
			case 4:
				glyph, c = g.Splash4, design.Sonar
			case 3:
				glyph, c = g.Splash3, design.Sonar
			case 2:
				glyph, c = g.Splash2, design.Spray
			case 1:
				glyph, c = g.Splash1, design.Swell
			}
			if x > 0 {
				line.WriteString(" ")
			}
			line.WriteString(t.Fg(c).Render(glyph))
		}
		rows = append(rows, line.String())
	}

	inner := lipgloss.JoinVertical(lipgloss.Left, rows...)
	width := lipgloss.Width(inner) + 2
	title := " " + design.Copy.BoardEnemy() + " "
	top := border.Render(b.TopLeft+b.Horizontal) + t.Fg(design.Mist).Render(title) +
		border.Render(strings.Repeat(b.Horizontal, max(0, width-lipgloss.Width(title)-1))+b.TopRight)
	var out []string
	out = append(out, top)
	for _, r := range rows {
		out = append(out, border.Render(b.Vertical)+" "+r+padRight("", width-lipgloss.Width(r)-1)+border.Render(b.Vertical))
	}
	out = append(out, border.Render(b.BottomLeft+strings.Repeat(b.Horizontal, width)+b.BottomRight))
	return strings.Join(out, "\n")
}

func padLeft(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat(" ", n-len(s)) + s
}

func padRight(s string, n int) string {
	if n <= len(s) {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}
