package game

import "errors"

// Result is what a single shot did.
type Result uint8

// Shot results.
const (
	Miss Result = iota
	Hit
	Sunk // a hit that sank its ship
)

// Mark is what the shooter knows about a cell of the enemy board.
type Mark uint8

// Marks.
const (
	Unknown Mark = iota
	Missed
	Struck // hit; the ship may or may not be sunk (see View.Sunk)
)

// Shot errors.
var (
	ErrAlreadyShot = errors.New("game: cell already shot")
	ErrBadTarget   = errors.New("game: not a cell")
)

// Board is one fleet under fire: the hidden layout plus every shot taken at
// it.
type Board struct {
	layout Layout
	owner  [Cells]int8 // ship kind on the cell, or -1
	shot   [Cells]bool
	hits   [NumKinds]int
	afloat int
}

// NewBoard returns a board for a layout. The layout must be valid
// (Layout.Validate).
func NewBoard(l Layout) *Board {
	b := &Board{layout: l, afloat: NumKinds}
	for i := range b.owner {
		b.owner[i] = -1
	}
	for _, s := range l {
		cells, _ := s.Cells()
		for _, c := range cells {
			b.owner[c] = int8(s.Kind)
		}
	}
	return b
}

// Layout returns the hidden layout. Only the owner and the end-of-game
// reveal may see it.
func (b *Board) Layout() Layout { return b.layout }

// Fire resolves one shot. On Sunk, ship is the ship that went down.
func (b *Board) Fire(c Cell) (r Result, ship Ship, err error) {
	if !c.Valid() {
		return Miss, Ship{}, ErrBadTarget
	}
	if b.shot[c] {
		return Miss, Ship{}, ErrAlreadyShot
	}
	b.shot[c] = true
	k := b.owner[c]
	if k < 0 {
		return Miss, Ship{}, nil
	}
	b.hits[k]++
	if b.hits[k] < Kind(k).Len() {
		return Hit, Ship{}, nil
	}
	b.afloat--
	return Sunk, b.layout[k], nil
}

// Shot reports whether c has been fired at.
func (b *Board) Shot(c Cell) bool { return b.shot[c] }

// Afloat is the number of ships not yet sunk.
func (b *Board) Afloat() int { return b.afloat }

// Unshot is the number of cells not yet fired at.
func (b *Board) Unshot() int {
	n := 0
	for _, s := range b.shot {
		if !s {
			n++
		}
	}
	return n
}

// View is everything the shooter is allowed to know about this board: the
// mark on every cell and the ships already sunk (whose positions are
// revealed on sinking). It never contains an unsunk ship's cell that has not
// been hit.
type View struct {
	Marks [Cells]Mark
	Sunk  []Ship
}

// View returns the shooter's view of the board.
func (b *Board) View() View {
	var v View
	for c := range Cell(Cells) {
		switch {
		case !b.shot[c]:
		case b.owner[c] < 0:
			v.Marks[c] = Missed
		default:
			v.Marks[c] = Struck
		}
	}
	for k, s := range b.layout {
		if b.hits[k] == s.Kind.Len() {
			v.Sunk = append(v.Sunk, s)
		}
	}
	return v
}
