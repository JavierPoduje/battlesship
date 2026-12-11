package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

type color struct {
	Name   string
	Hex    string `json:"hex"`
	ANSI16 string `json:"ansi16"`
	Use    string `json:"use"`
}

type glyph struct {
	Name    string
	Unicode string `json:"unicode"`
	ASCII   string `json:"ascii"`
}

type copyEntry struct {
	Key    string
	Text   string
	Params []string
}

type design struct {
	Colors  []color
	Glyphs  []glyph
	Borders []glyph
	Layout  []kv
	Motion  []kv
	Fonts   []kv
	Copy    []copyEntry
}

type kv struct {
	Name  string
	Value any
}

var (
	hexRe         = regexp.MustCompile(`^#[0-9A-F]{6}$`)
	copyKeyRe     = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*(\.[a-z][a-zA-Z0-9]*)+$`)
	placeholderRe = regexp.MustCompile(`\{([a-z][a-zA-Z0-9]*)\}`)
)

func loadDesign(dir string) (*design, error) {
	var tokens struct {
		Colors  map[string]color       `json:"colors"`
		Glyphs  map[string]glyph       `json:"glyphs"`
		Borders map[string]glyph       `json:"borders"`
		Layout  map[string]json.Number `json:"layout"`
		Motion  map[string]json.Number `json:"motion"`
		Fonts   map[string]string      `json:"fonts"`
	}
	if err := readJSON(filepath.Join(dir, "tokens.json"), &tokens); err != nil {
		return nil, err
	}
	var rawCopy map[string]string
	if err := readJSON(filepath.Join(dir, "copy.json"), &rawCopy); err != nil {
		return nil, err
	}

	d := &design{}
	for _, name := range sortedKeys(tokens.Colors) {
		c := tokens.Colors[name]
		c.Name = name
		if !hexRe.MatchString(c.Hex) {
			return nil, fmt.Errorf("color %q: hex %q must be #RRGGBB uppercase", name, c.Hex)
		}
		d.Colors = append(d.Colors, c)
	}
	for _, set := range []struct {
		in  map[string]glyph
		out *[]glyph
	}{{tokens.Glyphs, &d.Glyphs}, {tokens.Borders, &d.Borders}} {
		for _, name := range sortedKeys(set.in) {
			g := set.in[name]
			g.Name = name
			if g.Unicode == "" || g.ASCII == "" {
				return nil, fmt.Errorf("glyph %q needs both unicode and ascii", name)
			}
			// A glyph wider than one cell breaks every grid it appears in
			// (emoji-presentation characters render two cells wide in most
			// terminals), so the generator refuses them outright.
			if w := ansi.StringWidth(g.Unicode); w != 1 {
				return nil, fmt.Errorf("glyph %q: %q is %d cells wide, must be exactly 1", name, g.Unicode, w)
			}
			for _, r := range g.ASCII {
				if r > unicode.MaxASCII {
					return nil, fmt.Errorf("glyph %q: ascii fallback %q is not ASCII", name, g.ASCII)
				}
			}
			*set.out = append(*set.out, g)
		}
	}
	for _, name := range sortedKeys(tokens.Layout) {
		n, err := tokens.Layout[name].Int64()
		if err != nil {
			return nil, fmt.Errorf("layout %q: %w", name, err)
		}
		d.Layout = append(d.Layout, kv{name, n})
	}
	for _, name := range sortedKeys(tokens.Motion) {
		if _, err := tokens.Motion[name].Float64(); err != nil {
			return nil, fmt.Errorf("motion %q: %w", name, err)
		}
		// Keep the literal text so 0.6 stays 0.6 in both languages.
		d.Motion = append(d.Motion, kv{name, tokens.Motion[name].String()})
	}
	for _, name := range sortedKeys(tokens.Fonts) {
		d.Fonts = append(d.Fonts, kv{name, tokens.Fonts[name]})
	}
	for _, key := range sortedKeys(rawCopy) {
		if strings.HasPrefix(key, "$") {
			continue
		}
		if !copyKeyRe.MatchString(key) {
			return nil, fmt.Errorf("copy key %q must look like section.name", key)
		}
		text := rawCopy[key]
		var params []string
		seen := map[string]bool{}
		for _, m := range placeholderRe.FindAllStringSubmatch(text, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				params = append(params, m[1])
			}
		}
		d.Copy = append(d.Copy, copyEntry{Key: key, Text: text, Params: params})
	}
	return d, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		if !strings.HasPrefix(k, "$") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// goName turns "cursorOpen" or "presence.atSea" into "CursorOpen" / "PresenceAtSea".
func goName(s string) string {
	var b strings.Builder
	upper := true
	for _, r := range s {
		if r == '.' || r == '-' || r == '_' {
			upper = true
			continue
		}
		if upper {
			b.WriteRune(unicode.ToUpper(r))
			upper = false
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// kebab turns "cursorOpen" into "cursor-open" for CSS custom properties.
func kebab(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
