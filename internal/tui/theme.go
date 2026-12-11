// Package tui is the terminal client. Every color, glyph and sentence comes
// from package design, which is generated from the same source as the web
// client, so the two read as one product.
package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/JavierPoduje/battlesship/internal/design"
)

// Theme resolves design tokens into Lip Gloss styles for one terminal.
type Theme struct {
	Profile colorprofile.Profile
	Set     design.Set
}

// NewTheme picks the character set; colors are resolved lazily per profile.
func NewTheme(profile colorprofile.Profile, ascii bool) Theme {
	set := design.Unicode
	if ascii || profile <= colorprofile.ASCII {
		set = design.ASCII
	}
	return Theme{Profile: profile, Set: set}
}

// Color returns the terminal color for a token. On 16-color terminals the
// hand-picked fallback is used, because automatic downsampling turns every
// navy in the palette into plain black.
func (t Theme) Color(c design.Color) color.Color {
	if t.Profile == colorprofile.ANSI {
		return lipgloss.ANSIColor(c.ANSI16)
	}
	return lipgloss.Color(c.Hex)
}

// Background is the color painted behind the whole screen, or nil when the
// terminal cannot show it faithfully (then the user's own background stays).
func (t Theme) Background() color.Color {
	if t.Profile < colorprofile.ANSI256 {
		return nil
	}
	return lipgloss.Color(design.Abyss.Hex)
}

// Fg is a style with a foreground token.
func (t Theme) Fg(c design.Color) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(t.Color(c))
}
