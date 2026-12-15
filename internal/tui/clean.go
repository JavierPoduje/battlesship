package tui

import (
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"rsc.io/qr"

	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// clean makes a string from the network safe to draw: escape sequences,
// control characters and bidirectional overrides are removed, so another
// player's name can never move the cursor, retitle the window, write the
// clipboard or reorder the screen.
func clean(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), r == ' ', r == ' ',
			r >= '‪' && r <= '‮', r >= '⁦' && r <= '⁩', r == '‎', r == '‏':
			return -1
		}
		return r
	}, s)
}

// cleanIn sanitizes every string field of an incoming message that another
// person could have influenced. It is the client's one input boundary.
func cleanIn(m proto.Message) proto.Message {
	switch m := m.(type) {
	case proto.Hello:
		m.You.Label = clean(m.You.Label)
		return m
	case proto.MatchSnapshot:
		for i := range m.Seats {
			m.Seats[i].Label = clean(m.Seats[i].Label)
		}
		return m
	case proto.RoomStatus:
		m.Code = clean(m.Code)
		return m
	case proto.Lobby:
		m.Games = slices.Clone(m.Games)
		for i := range m.Games {
			for p := range m.Games[i].Seats {
				m.Games[i].Seats[p].Label = clean(m.Games[i].Seats[p].Label)
			}
		}
		return m
	case proto.Ticker:
		m.Items = slices.Clone(m.Items)
		for i := range m.Items {
			m.Items[i].Winner, m.Items[i].Loser = clean(m.Items[i].Winner), clean(m.Items[i].Loser)
		}
		return m
	case proto.Error:
		m.Message = clean(m.Message)
		return m
	}
	return m
}

// qrLines draws a QR code with half blocks: two modules per text row, dark
// on light (scanners expect that), with a two-module quiet zone.
func (t Theme) qrLines(text string) []string {
	c, err := qr.Encode(text, qr.L)
	if err != nil {
		return nil
	}
	const quiet = 2
	n := c.Size + 2*quiet
	black := func(x, y int) bool {
		x, y = x-quiet, y-quiet
		return x >= 0 && y >= 0 && x < c.Size && y < c.Size && c.Black(x, y)
	}
	style := t.Fg(design.Abyss).Background(t.Color(design.Foam))
	var out []string
	for y := 0; y < n; y += 2 {
		var b strings.Builder
		for x := range n {
			top, bottom := black(x, y), y+1 < n && black(x, y+1)
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		out = append(out, style.Render(b.String()))
	}
	return out
}
