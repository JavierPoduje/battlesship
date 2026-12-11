// Package design exposes the battlesship design tokens to Go code. Almost all
// of it is generated from design/*.json by cmd/gen (see tokens_gen.go); this
// file holds the few hand-written types the generated code refers to.
package design

// Color is one palette entry. Hex is the truecolor value; ANSI16 is the
// hand-picked fallback for 16-color terminals, where automatic downsampling of
// dark navies tends to land on black-on-black.
type Color struct {
	Name   string
	Hex    string
	ANSI16 int
}

// Set bundles the glyphs and borders for one character set, so a renderer can
// switch between Unicode and plain ASCII with a single value.
type Set struct {
	Glyphs  Glyphs
	Borders Borders
}

// Unicode is the default character set.
var Unicode = Set{Glyphs: UnicodeGlyphs, Borders: UnicodeBorders}

// ASCII is the fallback for terminals or fonts without the Unicode glyphs.
var ASCII = Set{Glyphs: ASCIIGlyphs, Borders: ASCIIBorders}
