// Package game holds the rules of battlesship: cells, fleets, layouts, shot
// resolution and the Classic and Salvo turn rules. It is pure: no I/O, no
// clock, no randomness except a caller-supplied source.
package game

import (
	"errors"
	"fmt"
	"strconv"
)

// Size is the side of the square board.
const Size = 10

// Cells is the number of cells on a board.
const Cells = Size * Size

// Cell is a board coordinate, row*Size+col. Valid cells are 0..Cells-1.
type Cell uint8

// At returns the cell at row r, column c. It does not check bounds.
func At(r, c int) Cell { return Cell(r*Size + c) }

// Row is the 0-based row (the number in "G3", minus one).
func (c Cell) Row() int { return int(c) / Size }

// Col is the 0-based column (the letter in "G3").
func (c Cell) Col() int { return int(c) % Size }

// Valid reports whether c is on the board.
func (c Cell) Valid() bool { return c < Cells }

// String renders the cell as the players see it: column letter A–J, row 1–10.
func (c Cell) String() string {
	if !c.Valid() {
		return fmt.Sprintf("Cell(%d)", uint8(c))
	}
	return string(rune('A'+c.Col())) + strconv.Itoa(c.Row()+1)
}

// ErrBadCell is returned for text that does not name a cell.
var ErrBadCell = errors.New("game: not a cell")

// ParseCell reads "G3" or "g3" (column letter, then row 1–10).
func ParseCell(s string) (Cell, error) {
	if len(s) < 2 || len(s) > 3 {
		return 0, ErrBadCell
	}
	col := int(s[0]|0x20) - 'a'
	row, err := strconv.Atoi(s[1:])
	if err != nil || s[1] == '0' || s[1] == '+' || s[1] == '-' || col < 0 || col >= Size || row < 1 || row > Size {
		return 0, ErrBadCell
	}
	return At(row-1, col), nil
}
