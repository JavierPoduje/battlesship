// Package og renders the link-preview images (Open Graph, 1200×630) of a
// finished game and of a captain's profile, in the design palette.
package og

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// Size of every image.
const (
	W = 1200
	H = 630
)

// shortcut: Go Mono stands in for JetBrains Mono, which ships only as woff2
// (Go cannot read it); vendor the TTF if the previews should match exactly.
var faces = sync.OnceValue(func() map[string]font.Face {
	out := map[string]font.Face{}
	for name, spec := range map[string]struct {
		ttf  []byte
		size float64
	}{"title": {gomonobold.TTF, 52}, "body": {gomono.TTF, 28}, "small": {gomono.TTF, 22}} {
		f, err := opentype.Parse(spec.ttf)
		if err != nil {
			panic(err) // embedded fonts: cannot fail
		}
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: spec.size, DPI: 72, Hinting: font.HintingFull})
		if err != nil {
			panic(err)
		}
		out[name] = face
	}
	return out
})

func rgb(c design.Color) color.RGBA {
	v, _ := strconv.ParseUint(strings.TrimPrefix(c.Hex, "#"), 16, 32)
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

type canvas struct{ img *image.RGBA }

func newCanvas() canvas {
	c := canvas{image.NewRGBA(image.Rect(0, 0, W, H))}
	draw.Draw(c.img, c.img.Bounds(), image.NewUniform(rgb(design.Abyss)), image.Point{}, draw.Src)
	return c
}

func (c canvas) rect(x, y, w, h int, col color.Color) {
	draw.Draw(c.img, image.Rect(x, y, x+w, y+h), image.NewUniform(col), image.Point{}, draw.Over)
}

// text draws s with its baseline at y, clipped to maxW pixels.
func (c canvas) text(face string, s string, x, y, maxW int, col design.Color) {
	f := faces()[face]
	for font.MeasureString(f, s).Ceil() > maxW && len(s) > 1 {
		s = string([]rune(s)[:len([]rune(s))-1])
	}
	d := font.Drawer{Dst: c.img, Src: image.NewUniform(rgb(col)), Face: f, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

func (c canvas) brand() {
	c.text("small", "battlesship.com · ssh battlesship.com", 64, H-40, W-128, design.Sonar)
}

func (c canvas) png() ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, c.img)
	return b.Bytes(), err
}

// board draws one fleet's final board at (x, y), cells px wide.
func (c canvas) board(x, y, px int, b proto.Board, fleet []proto.Ship) {
	var marks [game.Cells]design.Color
	for i := range marks {
		marks[i] = design.Swell
	}
	ships := map[game.Cell]bool{}
	for _, w := range fleet {
		if s, ok := proto.ToShip(w); ok {
			cells, _ := s.Cells()
			for _, cell := range cells {
				ships[cell] = true
			}
		}
	}
	shots := map[game.Cell]string{}
	for _, s := range b.Shots {
		if cell, err := game.ParseCell(s.Cell); err == nil {
			shots[cell] = s.Result
		}
	}
	sunk := map[game.Cell]bool{}
	for _, w := range b.Sunk {
		if s, ok := proto.ToShip(w); ok {
			cells, _ := s.Cells()
			for _, cell := range cells {
				sunk[cell] = true
			}
		}
	}
	c.rect(x-8, y-8, game.Size*px+16, game.Size*px+16, rgb(design.Hull))
	for i := range game.Cells {
		cell := game.Cell(i)
		cx, cy := x+cell.Col()*px, y+cell.Row()*px
		in := px / 6
		switch {
		case sunk[cell]:
			c.rect(cx+in, cy+in, px-2*in, px-2*in, rgb(design.Ember))
		case shots[cell] == "hit" || shots[cell] == "sunk":
			c.rect(cx+in, cy+in, px-2*in, px-2*in, rgb(design.Flare))
		case ships[cell]:
			c.rect(cx+in, cy+in, px-2*in, px-2*in, rgb(design.Mist))
		case shots[cell] == "miss":
			c.rect(cx+px/2-4, cy+px/2-4, 8, 8, rgb(design.Spray))
		default:
			c.rect(cx+px/2-2, cy+px/2-2, 4, 4, rgb(design.Swell))
		}
	}
}

var reasons = map[string]string{
	"sunk": design.Copy.EndReasonSunk(), "resign": design.Copy.EndReasonResign(), "timeout": design.Copy.EndReasonTimeout(),
	"abandon": design.Copy.EndReasonAbandon(), "abort": design.Copy.EndReasonAbort(),
}

// Game is a finished game's final position: both boards, fleets shown.
func Game(r proto.Replay) ([]byte, error) {
	c := newCanvas()
	c.text("title", r.Seats[0].Label+" vs "+r.Seats[1].Label, 64, 96, W-128, design.Foam)
	line := design.Copy.EndOver()
	if r.Result.Winner >= 0 {
		line = design.Copy.EndWonBy(r.Seats[r.Result.Winner].Label)
	}
	line += " · " + reasons[r.Result.Reason] + " · " + r.Mode
	if r.Rated {
		line += " · rated"
	}
	c.text("body", line, 64, 142, W-128, design.Mist)
	var boards [2]proto.Board
	for _, v := range r.Volleys {
		boards[1-v.Player].Shots = append(boards[1-v.Player].Shots, v.Shots...)
		for _, s := range v.Shots {
			if s.Sunk != nil {
				boards[1-v.Player].Sunk = append(boards[1-v.Player].Sunk, *s.Sunk)
			}
		}
	}
	const px = 36
	for p := range 2 {
		x := 140 + p*(game.Size*px+200)
		c.board(x, 190, px, boards[p], r.Result.Reveal[p].Layout)
	}
	c.brand()
	return c.png()
}

// Profile is a captain's card: ratings, record and placement heatmap.
func Profile(p proto.Profile) ([]byte, error) {
	c := newCanvas()
	c.text("title", p.Handle, 64, 110, 620, design.Foam)
	y := 180
	for _, s := range p.Pools {
		r := strconv.Itoa(s.Rating)
		if s.Provisional {
			r += "?"
		}
		line := fmt.Sprintf("%-8s %-6s %dW %dL", s.Pool, r, s.Wins, s.Losses)
		if s.Rank > 0 {
			line += fmt.Sprintf("  #%d", s.Rank)
		}
		c.text("body", line, 64, y, 620, design.Foam)
		y += 44
	}
	if len(p.Pools) == 0 {
		c.text("body", design.Copy.ProfileUnrated(), 64, y, 620, design.Mist)
		y += 44
	}
	if p.Games > 0 {
		c.text("small", design.Copy.ProfileGames(strconv.Itoa(p.Games), strconv.Itoa(p.Accuracy), strconv.FormatFloat(p.ShotsToWin, 'f', 1, 64)), 64, y+16, 620, design.Mist)
	}
	// Placement heatmap, tinted sonar.
	const px, x0, y0 = 38, 740, 120
	c.text("small", design.Copy.ProfilePlacement(), x0, y0-24, 400, design.Mist)
	top := 1
	for _, n := range p.Placement {
		top = max(top, n)
	}
	c.rect(x0-8, y0-8, game.Size*px+16, game.Size*px+16, rgb(design.Hull))
	bg, fg := rgb(design.Hull), rgb(design.Sonar)
	for i := range game.Cells {
		n := 0
		if i < len(p.Placement) {
			n = p.Placement[i]
		}
		t := float64(n) / float64(top)
		mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-t) + float64(b)*t) }
		col := color.RGBA{mix(bg.R, fg.R), mix(bg.G, fg.G), mix(bg.B, fg.B), 255}
		c.rect(x0+(i%game.Size)*px+3, y0+(i/game.Size)*px+3, px-6, px-6, col)
	}
	c.brand()
	return c.png()
}
