package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeDesign(t *testing.T, tokens, copyJSON string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "design"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"tokens.json": tokens, "copy.json": copyJSON} {
		if err := os.WriteFile(filepath.Join(dir, "design", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const okTokens = `{"colors":{"abyss":{"hex":"#0A1020","ansi16":"0"}},"glyphs":{"water":{"unicode":"·","ascii":"."}},"borders":{},"layout":{"minCols":80},"fonts":{"mono":"X"}}`

func TestRealDesignGenerates(t *testing.T) {
	if _, err := generate("../.."); err != nil {
		t.Fatal(err)
	}
}

func TestRejectsBadInput(t *testing.T) {
	cases := map[string]struct{ tokens, copy, want string }{
		"wide glyph":    {strings.Replace(okTokens, `"·"`, `"⚓"`, 1), `{}`, "cells wide"},
		"non-ascii fb":  {strings.Replace(okTokens, `"ascii":"."`, `"ascii":"·"`, 1), `{}`, "not ASCII"},
		"lowercase hex": {strings.Replace(okTokens, "#0A1020", "#0a1020", 1), `{}`, "uppercase"},
		"bad copy key":  {okTokens, `{"Bad":"x"}`, "section.name"},
		"ansi16 range":  {strings.Replace(okTokens, `"ansi16":"0"`, `"ansi16":"16"`, 1), `{}`, "0-15"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := generate(writeDesign(t, tc.tokens, tc.copy))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestPlaceholdersBecomeParameters(t *testing.T) {
	outs, err := generate(writeDesign(t, okTokens, `{"shot.hit":"{cell}: hit {cell}, {ship}."}`))
	if err != nil {
		t.Fatal(err)
	}
	goSrc, ts := string(outs[0].content), string(outs[1].content)
	if !strings.Contains(goSrc, "func (copyTable) ShotHit(cell string, ship string) string") {
		t.Errorf("Go signature missing or wrong:\n%s", goSrc)
	}
	if !strings.Contains(ts, "shotHit: (p: { cell: Param; ship: Param }) => `${p.cell}: hit ${p.cell}, ${p.ship}.`") {
		t.Errorf("TS signature missing or wrong:\n%s", ts)
	}
}
