package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest/v2"
)

// render drives a splash to a fixed size and frame and returns its view.
func render(t *testing.T, opts Options, profile colorprofile.Profile, w, h, frames int) string {
	t.Helper()
	s := NewSplash(opts)
	s.Update(tea.ColorProfileMsg{Profile: profile})
	s.Update(tea.WindowSizeMsg{Width: w, Height: h})
	for range frames {
		s.Update(frameMsg(time.Time{}))
	}
	return s.View().Content
}

// Golden files are the reviewable record of what each screen looks like.
// Update them with: go test ./internal/tui -update
func TestSplashGolden(t *testing.T) {
	cases := []struct {
		name    string
		opts    Options
		profile colorprofile.Profile
		w, h    int
		frames  int
	}{
		{"unicode_80x24", Options{Seed: 7}, colorprofile.TrueColor, 80, 24, 6},
		{"ascii_80x24", Options{Seed: 7, ASCII: true}, colorprofile.TrueColor, 80, 24, 6},
		{"big_120x36", Options{Seed: 7}, colorprofile.TrueColor, 120, 36, 10},
		{"too_small_60x20", Options{Seed: 7}, colorprofile.TrueColor, 60, 20, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := render(t, tc.opts, tc.profile, tc.w, tc.h, tc.frames)
			golden.RequireEqual(t, []byte(ansi.Strip(out)))
		})
	}
}

func TestSplashFitsMinimumTerminal(t *testing.T) {
	out := ansi.Strip(render(t, Options{Seed: 1}, colorprofile.TrueColor, 80, 24, 3))
	lines := strings.Split(out, "\n")
	if len(lines) > 24 {
		t.Fatalf("splash is %d lines tall, want ≤ 24", len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > 80 {
			t.Fatalf("line %d is %d cells wide, want ≤ 80: %q", i, w, l)
		}
	}
}

func TestSixteenColorTerminalsUseFallbacks(t *testing.T) {
	theme := NewTheme(colorprofile.ANSI, false)
	if theme.Background() != nil {
		t.Fatal("16-color terminals must keep their own background")
	}
	if NewTheme(colorprofile.ASCII, false).Set.Glyphs.Water != "." {
		t.Fatal("ASCII profile must switch to the ASCII glyph set")
	}
}

// The full Bubble Tea loop: start, render the wordmark, quit on q.
func TestSplashProgramQuits(t *testing.T) {
	tm := teatest.NewTestModel(t, NewSplash(Options{Seed: 3}), teatest.WithInitialTermSize(80, 24))
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return bytes.Contains(b, []byte("battlesship"))
	}, teatest.WithDuration(3*time.Second))
	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}
