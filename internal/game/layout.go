package game

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math/rand/v2"
)

// Kind is a ship class. The fleet has exactly one of each, in this order.
type Kind uint8

// The fleet, largest first. Fleet order is the canonical order everywhere.
const (
	Carrier Kind = iota
	Dreadnought
	Cruiser
	Submarine
	Destroyer
	NumKinds = 5
)

var kindLen = [NumKinds]int{5, 4, 3, 3, 2}

var kindID = [NumKinds]string{"carrier", "dreadnought", "cruiser", "submarine", "destroyer"}

// FleetCells is the number of cells the whole fleet covers.
const FleetCells = 17

// Len is the ship's length in cells.
func (k Kind) Len() int { return kindLen[k] }

// String is the stable id ("carrier"); display names live in design/copy.json
// under "ship.<id>".
func (k Kind) String() string {
	if k >= NumKinds {
		return fmt.Sprintf("Kind(%d)", uint8(k))
	}
	return kindID[k]
}

// Dir is a ship's orientation.
type Dir uint8

// Orientations.
const (
	Horizontal Dir = iota // grows to the right (increasing column)
	Vertical              // grows down (increasing row)
)

// Ship is one placed ship: its bow cell and the direction it extends in.
type Ship struct {
	Kind Kind
	Bow  Cell
	Dir  Dir
}

// Cells lists the ship's cells from the bow, or ok=false if any is off the
// board or the ship's fields are out of range.
func (s Ship) Cells() (cells []Cell, ok bool) {
	if s.Kind >= NumKinds || !s.Bow.Valid() || s.Dir > Vertical {
		return nil, false
	}
	r, c := s.Bow.Row(), s.Bow.Col()
	n := s.Kind.Len()
	if (s.Dir == Horizontal && c+n > Size) || (s.Dir == Vertical && r+n > Size) {
		return nil, false
	}
	cells = make([]Cell, n)
	for i := range n {
		if s.Dir == Horizontal {
			cells[i] = At(r, c+i)
		} else {
			cells[i] = At(r+i, c)
		}
	}
	return cells, true
}

// Layout is a whole fleet. Layout[k] is the ship of kind k.
type Layout [NumKinds]Ship

// Layout errors.
var (
	ErrWrongKind   = errors.New("game: ship in the wrong fleet slot")
	ErrOffBoard    = errors.New("game: ship off the board")
	ErrOverlap     = errors.New("game: ships overlap")
	ErrBadEncoding = errors.New("game: bad layout encoding")
)

// Validate checks that every slot holds its own kind, in bounds, with no two
// ships sharing a cell. Touching is allowed.
func (l Layout) Validate() error {
	var used [Cells]bool
	for k, s := range l {
		if s.Kind != Kind(k) {
			return fmt.Errorf("%w: slot %d holds %v", ErrWrongKind, k, s.Kind)
		}
		cells, ok := s.Cells()
		if !ok {
			return fmt.Errorf("%w: %v", ErrOffBoard, s.Kind)
		}
		for _, c := range cells {
			if used[c] {
				return fmt.Errorf("%w at %v", ErrOverlap, c)
			}
			used[c] = true
		}
	}
	return nil
}

// RandomLayout places the fleet uniformly at random: each ship in turn takes
// a random legal spot among those still free. It is what `a` (auto-place)
// and the placement timeout use.
func RandomLayout(r *rand.Rand) Layout {
	var l Layout
	var used [Cells]bool
	for k := range Kind(NumKinds) {
		for {
			s := Ship{Kind: k, Bow: Cell(r.IntN(Cells)), Dir: Dir(r.IntN(2))}
			cells, ok := s.Cells()
			if !ok || anyUsed(&used, cells) {
				continue
			}
			for _, c := range cells {
				used[c] = true
			}
			l[k] = s
			break
		}
	}
	return l
}

func anyUsed(used *[Cells]bool, cells []Cell) bool {
	for _, c := range cells {
		if used[c] {
			return true
		}
	}
	return false
}

// EncodingVersion is the first byte of every canonical layout encoding.
// The encoding is part of the protocol (commitments hash it): change it only
// with a new version.
const EncodingVersion = 1

// encodedLen is version + (bow, dir) per ship.
const encodedLen = 1 + 2*NumKinds

// Encode returns the canonical encoding: the version byte, then for each
// ship in fleet order its bow cell and direction.
func (l Layout) Encode() []byte {
	b := make([]byte, 0, encodedLen)
	b = append(b, EncodingVersion)
	for _, s := range l {
		b = append(b, byte(s.Bow), byte(s.Dir))
	}
	return b
}

// DecodeLayout reverses Encode and validates the result, so a decoded
// layout is always playable.
func DecodeLayout(b []byte) (Layout, error) {
	var l Layout
	if len(b) != encodedLen || b[0] != EncodingVersion {
		return l, ErrBadEncoding
	}
	for k := range Kind(NumKinds) {
		l[k] = Ship{Kind: k, Bow: Cell(b[1+2*k]), Dir: Dir(b[2+2*k])}
	}
	if err := l.Validate(); err != nil {
		return Layout{}, err
	}
	return l, nil
}

// Commit is the fleet commitment shown before the first shot:
// SHA-256(Encode(layout) ‖ salt). See docs/adr/0003-fleet-commitments.md.
func Commit(l Layout, salt [32]byte) [32]byte {
	return sha256.Sum256(append(l.Encode(), salt[:]...))
}
