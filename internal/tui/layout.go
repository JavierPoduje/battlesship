package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/JavierPoduje/battlesship/internal/design"
)

// block is a rectangle of rendered lines, all exactly w cells wide.
type block struct {
	lines []string
	w     int
}

func (b block) h() int { return len(b.lines) }

// fit pads (or cuts) a rendered line to exactly w cells.
func fit(s string, w int) string {
	n := lipgloss.Width(s)
	if n > w {
		return truncate(s, w)
	}
	return s + strings.Repeat(" ", w-n)
}

func truncate(s string, w int) string {
	return lipgloss.NewStyle().MaxWidth(w).Render(s)
}

// section is one titled part of a panel.
type section struct {
	title string
	body  []string
}

// panel draws a rounded box w cells wide around body lines, with the title
// in mist caps on the top border (design/screens.md: Panels).
// wordmark is the logo: battle·ssh·ip, the ssh in the brand colour, the
// same as on the web.
func (t Theme) wordmark() string {
	name := design.Copy.AppName()
	i := strings.Index(name, "ssh")
	if i < 0 {
		return t.Fg(design.Sonar).Bold(true).Render(name)
	}
	plain := t.Fg(design.Foam).Bold(true)
	return plain.Render(name[:i]) + t.Fg(design.Sonar).Bold(true).Render("ssh") + plain.Render(name[i+3:])
}

func (t Theme) panel(title string, body []string, w int) block {
	return t.panels(w, section{title, body})
}

// panels draws one box with several sections, divided by ├─ TITLE ─┤ rules.
func (t Theme) panels(w int, secs ...section) block {
	b := t.Set.Borders
	border := t.Fg(design.Grid)
	rule := func(left, right, title string) string {
		out := border.Render(left + b.Horizontal)
		used := 2
		if title != "" {
			c := " " + title + " "
			out += t.Fg(design.Mist).Render(c)
			used += lipgloss.Width(c)
		}
		return out + border.Render(strings.Repeat(b.Horizontal, max(0, w-used-1))+right)
	}
	var lines []string
	for i, sec := range secs {
		if i == 0 {
			lines = append(lines, rule(b.TopLeft, b.TopRight, sec.title))
		} else {
			lines = append(lines, rule(b.TeeLeft, b.TeeRight, sec.title))
		}
		for _, l := range sec.body {
			lines = append(lines, border.Render(b.Vertical)+fit(l, w-2)+border.Render(b.Vertical))
		}
	}
	lines = append(lines, border.Render(b.BottomLeft+strings.Repeat(b.Horizontal, w-2)+b.BottomRight))
	return block{lines: lines, w: w}
}

// beside joins blocks left to right with gap spaces, top-aligned.
func beside(gap int, bs ...block) block {
	h := 0
	for _, b := range bs {
		h = max(h, b.h())
	}
	out := block{lines: make([]string, h)}
	for i, b := range bs {
		if i > 0 {
			out.w += gap
		}
		for y := range h {
			if i > 0 {
				out.lines[y] += strings.Repeat(" ", gap)
			}
			if y < b.h() {
				out.lines[y] += b.lines[y]
			} else {
				out.lines[y] += strings.Repeat(" ", b.w)
			}
		}
		out.w += b.w
	}
	return out
}

// text is a block of plain lines padded to w.
func text(w int, lines ...string) block {
	out := block{w: w}
	for _, l := range lines {
		out.lines = append(out.lines, fit(l, w))
	}
	return out
}

// below stacks blocks top to bottom, all padded to the widest.
func below(bs ...block) block {
	w := 0
	for _, b := range bs {
		w = max(w, b.w)
	}
	out := block{w: w}
	for _, b := range bs {
		for _, l := range b.lines {
			out.lines = append(out.lines, fit(l, w))
		}
	}
	return out
}

// indent shifts a block right by n cells.
func indent(n int, b block) block {
	out := block{w: b.w + n}
	for _, l := range b.lines {
		out.lines = append(out.lines, strings.Repeat(" ", n)+l)
	}
	return out
}

// hint is one key hint: the key in sonar, the label muted.
type hint struct{ key, label string }

func (t Theme) hints(hs ...hint) string {
	parts := make([]string, 0, len(hs))
	for _, h := range hs {
		h.key = t.keyName(h.key)
		parts = append(parts, t.Fg(design.Sonar).Render(h.key)+" "+t.Fg(design.Mist).Render(h.label))
	}
	return " " + strings.Join(parts, "   ")
}

func padLeft(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat(" ", n-len(s)) + s
}

var asciiKeys = strings.NewReplacer("←↑→↓", "arrows", "↑↓", "up/dn", "⏎", "enter", "⌫", "bksp")

func (t Theme) isASCII() bool { return t.Set.Borders.TopLeft == design.ASCII.Borders.TopLeft }

func (t Theme) keyName(k string) string {
	if t.isASCII() {
		return asciiKeys.Replace(k)
	}
	return k
}
