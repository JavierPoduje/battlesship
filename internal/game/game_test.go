package game

import (
	"errors"
	"math/rand/v2"
	"testing"
)

func rng(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, seed)) }

// fixed is a known valid layout: every ship horizontal from column A, on
// rows 1, 3, 5, 7 and 9.
func fixed() Layout {
	var l Layout
	for k := range Kind(NumKinds) {
		l[k] = Ship{Kind: k, Bow: At(2*int(k), 0), Dir: Horizontal}
	}
	return l
}

func TestParseCell(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Cell
		ok   bool
	}{
		{"A1", 0, true},
		{"j10", 99, true},
		{"G3", At(2, 6), true},
		{"B10", At(9, 1), true},
		{"A0", 0, false},
		{"A11", 0, false},
		{"K1", 0, false},
		{"A01", 0, false},
		{"A+1", 0, false},
		{"1A", 0, false},
		{"", 0, false},
		{"A", 0, false},
		{"A100", 0, false},
	} {
		got, err := ParseCell(tc.in)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("ParseCell(%q) = %v, %v; want %v ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
		if tc.ok && got.String() != string(tc.in[0]&^0x20)+tc.in[1:] {
			t.Errorf("%v.String() does not round-trip %q", got, tc.in)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := fixed()
	if err := ok.Validate(); err != nil {
		t.Fatalf("fixed layout: %v", err)
	}
	touching := ok
	touching[Destroyer] = Ship{Kind: Destroyer, Bow: At(1, 0), Dir: Horizontal} // row 2, against the carrier
	for name, tc := range map[string]struct {
		l    Layout
		want error
	}{
		"touching is allowed": {touching, nil},
		"off the right edge":  {with(ok, Ship{Kind: Carrier, Bow: At(0, 6), Dir: Horizontal}), ErrOffBoard},
		"off the bottom":      {with(ok, Ship{Kind: Dreadnought, Bow: At(7, 9), Dir: Vertical}), ErrOffBoard},
		"bad direction":       {with(ok, Ship{Kind: Cruiser, Bow: 0, Dir: 2}), ErrOffBoard},
		"bad bow":             {with(ok, Ship{Kind: Cruiser, Bow: Cells, Dir: Horizontal}), ErrOffBoard},
		"overlap":             {with(ok, Ship{Kind: Destroyer, Bow: At(0, 4), Dir: Vertical}), ErrOverlap},
		"wrong slot":          {func() Layout { l := ok; l[Cruiser].Kind = Submarine; return l }(), ErrWrongKind},
	} {
		if err := tc.l.Validate(); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}

func with(l Layout, s Ship) Layout { l[s.Kind] = s; return l }

// Property: any random layout is valid and covers exactly 17 cells.
func TestRandomLayoutProperty(t *testing.T) {
	r := rng(1)
	for range 10_000 {
		l := RandomLayout(r)
		if err := l.Validate(); err != nil {
			t.Fatalf("%v: %v", l, err)
		}
		b := NewBoard(l)
		n := 0
		for _, k := range b.owner {
			if k >= 0 {
				n++
			}
		}
		if n != FleetCells {
			t.Fatalf("%v covers %d cells", l, n)
		}
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	r := rng(2)
	for range 1000 {
		l := RandomLayout(r)
		got, err := DecodeLayout(l.Encode())
		if err != nil || got != l {
			t.Fatalf("round trip %v: %v, %v", l, got, err)
		}
	}
	// The v1 encoding is frozen: commitments made today must verify forever.
	want := []byte{1, 0, 0, 20, 0, 40, 0, 60, 0, 80, 0}
	if got := fixed().Encode(); string(got) != string(want) {
		t.Fatalf("Encode(fixed) = %v, want %v", got, want)
	}
}

func TestCommit(t *testing.T) {
	var salt [32]byte
	a := Commit(fixed(), salt)
	salt[0] = 1
	if a == Commit(fixed(), salt) {
		t.Fatal("salt does not change the commitment")
	}
	if a != Commit(fixed(), [32]byte{}) {
		t.Fatal("commitment is not deterministic")
	}
}

func TestBoardFire(t *testing.T) {
	b := NewBoard(fixed())
	if r, _, err := b.Fire(At(1, 0)); r != Miss || err != nil {
		t.Fatalf("miss: %v %v", r, err)
	}
	if r, _, err := b.Fire(At(8, 0)); r != Hit || err != nil {
		t.Fatalf("hit: %v %v", r, err)
	}
	if _, _, err := b.Fire(At(8, 0)); !errors.Is(err, ErrAlreadyShot) {
		t.Fatalf("repeat: %v", err)
	}
	if v := b.View(); len(v.Sunk) != 0 || v.Marks[At(8, 1)] != Unknown {
		t.Fatalf("view leaks before sinking: %+v", v)
	}
	r, ship, err := b.Fire(At(8, 1))
	if r != Sunk || ship.Kind != Destroyer || err != nil || b.Afloat() != 4 {
		t.Fatalf("sink: %v %v %v afloat=%d", r, ship, err, b.Afloat())
	}
	if v := b.View(); len(v.Sunk) != 1 || v.Marks[At(1, 0)] != Missed || v.Marks[At(8, 1)] != Struck {
		t.Fatalf("view after sinking: %+v", v)
	}
}

// Property: a View never shows a ship cell that is unshot, whatever has
// happened (the leak rule, checked at the source).
func TestViewNeverLeaks(t *testing.T) {
	r := rng(3)
	for range 500 {
		b := NewBoard(RandomLayout(r))
		for _, c := range r.Perm(Cells)[:r.IntN(Cells)] {
			_, _, _ = b.Fire(Cell(c))
		}
		v := b.View()
		for c := range Cell(Cells) {
			if !b.Shot(c) && v.Marks[c] != Unknown {
				t.Fatalf("unshot %v marked %v", c, v.Marks[c])
			}
		}
		for _, s := range v.Sunk {
			cells, _ := s.Cells()
			for _, c := range cells {
				if !b.Shot(c) {
					t.Fatalf("sunk %v has unshot %v", s.Kind, c)
				}
			}
		}
	}
}

// Property: random legal play always ends, with the winner having fired at
// most 100 shots, and illegal volleys change nothing.
func TestGameAlwaysEnds(t *testing.T) {
	r := rng(4)
	for _, mode := range []Mode{Classic, Salvo} {
		for range 2000 {
			g, err := NewGame(mode, RandomLayout(r), RandomLayout(r))
			if err != nil {
				t.Fatal(err)
			}
			for turns := 0; ; turns++ {
				if _, over := g.Winner(); over {
					break
				}
				if turns > 200 {
					t.Fatalf("%v: no winner after 200 turns", mode)
				}
				p := g.Turn()
				if _, err := g.Fire(1-p, []Cell{0}); !errors.Is(err, ErrNotYourTurn) {
					t.Fatalf("out of turn: %v", err)
				}
				var cells []Cell
				for _, c := range r.Perm(Cells) {
					if !g.Board(1 - p).Shot(Cell(c)) {
						cells = append(cells, Cell(c))
					}
				}
				before := g.Board(1 - p).Unshot()
				if n := g.Volley() + 1; n <= len(cells) {
					if _, err := g.Fire(p, cells[:n]); !errors.Is(err, ErrShotCount) {
						t.Fatalf("%v: volley of %d: %v", mode, n, err)
					}
				}
				if g.Board(1-p).Unshot() != before {
					t.Fatal("an illegal volley landed shots")
				}
				shots, err := g.Fire(p, cells[:g.Volley()])
				if err != nil {
					t.Fatal(err)
				}
				if mode == Classic && len(shots) != 1 {
					t.Fatalf("classic volley of %d", len(shots))
				}
			}
			w, _ := g.Winner()
			if g.Shots(w) > Cells || g.Board(1-w).Afloat() != 0 {
				t.Fatalf("winner %d fired %d shots, loser afloat %d", w, g.Shots(w), g.Board(1-w).Afloat())
			}
			if _, err := g.Fire(g.Turn(), []Cell{0}); !errors.Is(err, ErrGameOver) {
				t.Fatalf("fire after the end: %v", err)
			}
		}
	}
}

func TestSalvoVolleyShrinks(t *testing.T) {
	g, _ := NewGame(Salvo, fixed(), fixed())
	if g.Volley() != 5 {
		t.Fatalf("opening salvo %d, want 5", g.Volley())
	}
	// Player 0 misses; player 1 sinks player 0's destroyer.
	_, _ = g.Fire(0, []Cell{At(1, 0), At(1, 1), At(1, 2), At(1, 3), At(1, 4)})
	if _, err := g.Fire(1, []Cell{At(8, 0), At(8, 1), At(1, 0), At(1, 1), At(1, 1)}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate in volley: %v", err)
	}
	_, _ = g.Fire(1, []Cell{At(8, 0), At(8, 1), At(1, 0), At(1, 1), At(1, 2)})
	if g.Volley() != 4 {
		t.Fatalf("salvo after losing a ship %d, want 4", g.Volley())
	}
}

func FuzzValidateLayout(f *testing.F) {
	f.Add(fixed().Encode()[1:])
	f.Add(make([]byte, 2*NumKinds))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 2*NumKinds {
			return
		}
		var l Layout
		for k := range Kind(NumKinds) {
			l[k] = Ship{Kind: k, Bow: Cell(b[2*k]), Dir: Dir(b[2*k+1])}
		}
		if l.Validate() != nil {
			return
		}
		seen := map[Cell]bool{}
		for _, s := range l {
			cells, ok := s.Cells()
			if !ok {
				t.Fatalf("valid layout with an off-board ship %+v", s)
			}
			for _, c := range cells {
				if !c.Valid() || seen[c] {
					t.Fatalf("valid layout with a bad cell %v", c)
				}
				seen[c] = true
			}
		}
		if len(seen) != FleetCells {
			t.Fatalf("valid layout covers %d cells", len(seen))
		}
	})
}

func FuzzDecodeLayout(f *testing.F) {
	f.Add(fixed().Encode())
	f.Add([]byte{1})
	f.Add([]byte{2, 0, 0, 20, 0, 40, 0, 60, 0, 80, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		l, err := DecodeLayout(b)
		if err != nil {
			return
		}
		if l.Validate() != nil || string(l.Encode()) != string(b) {
			t.Fatalf("decoded %v from %v but it does not re-encode or validate", l, b)
		}
	})
}
