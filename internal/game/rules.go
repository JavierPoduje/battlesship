package game

import (
	"errors"
	"fmt"
)

// Mode is a rule set. Classic and Salvo are separate rating pools.
type Mode uint8

// Modes.
const (
	Classic Mode = iota // one shot per turn; a hit does not grant another
	Salvo               // one shot per ship you still have afloat, resolved together
)

// ParseMode reads a pool id.
func ParseMode(s string) (Mode, bool) {
	switch s {
	case "classic":
		return Classic, true
	case "salvo":
		return Salvo, true
	}
	return 0, false
}

// String is the pool id: "classic" or "salvo".
func (m Mode) String() string {
	switch m {
	case Classic:
		return "classic"
	case Salvo:
		return "salvo"
	}
	return fmt.Sprintf("Mode(%d)", uint8(m))
}

// Turn errors.
var (
	ErrGameOver    = errors.New("game: game is over")
	ErrNotYourTurn = errors.New("game: not your turn")
	ErrShotCount   = errors.New("game: wrong number of shots")
	ErrDuplicate   = errors.New("game: same cell twice in one volley")
)

// Shot is one resolved shot of a volley.
type Shot struct {
	Cell   Cell
	Result Result
	Ship   Ship // set when Result is Sunk
}

// Game is the turn logic for two players, 0 and 1. Player 0 fires first.
// Time, resignation and aborts are the match's business, not the game's.
type Game struct {
	mode   Mode
	boards [2]*Board // boards[p] is player p's own fleet
	turn   int
	winner int // -1 while running
	shots  [2]int
}

// NewGame starts a battle between two placed fleets.
func NewGame(mode Mode, p0, p1 Layout) (*Game, error) {
	if mode > Salvo {
		return nil, fmt.Errorf("game: unknown mode %d", mode)
	}
	for i, l := range [2]Layout{p0, p1} {
		if err := l.Validate(); err != nil {
			return nil, fmt.Errorf("player %d: %w", i, err)
		}
	}
	return &Game{mode: mode, boards: [2]*Board{NewBoard(p0), NewBoard(p1)}, winner: -1}, nil
}

// Mode returns the rule set.
func (g *Game) Mode() Mode { return g.mode }

// Turn is the player to move.
func (g *Game) Turn() int { return g.turn }

// Winner returns the winner once every ship of one side is sunk.
func (g *Game) Winner() (player int, over bool) { return g.winner, g.winner >= 0 }

// Board returns player p's own board.
func (g *Game) Board(p int) *Board { return g.boards[p] }

// Shots is how many shots player p has fired.
func (g *Game) Shots(p int) int { return g.shots[p] }

// Volley is how many shots the player to move must fire now: 1 in Classic,
// one per own ship afloat in Salvo, never more than the cells left to shoot.
func (g *Game) Volley() int {
	n := 1
	if g.mode == Salvo {
		n = g.boards[g.turn].Afloat()
	}
	return min(n, g.boards[1-g.turn].Unshot())
}

// Fire plays player's volley. The whole volley is checked before any shot
// lands, so an illegal volley changes nothing.
func (g *Game) Fire(player int, cells []Cell) ([]Shot, error) {
	if g.winner >= 0 {
		return nil, ErrGameOver
	}
	if player != g.turn {
		return nil, ErrNotYourTurn
	}
	if len(cells) != g.Volley() {
		return nil, fmt.Errorf("%w: want %d, got %d", ErrShotCount, g.Volley(), len(cells))
	}
	target := g.boards[1-player]
	var seen [Cells]bool
	for _, c := range cells {
		if !c.Valid() {
			return nil, ErrBadTarget
		}
		if target.Shot(c) {
			return nil, fmt.Errorf("%w: %v", ErrAlreadyShot, c)
		}
		if seen[c] {
			return nil, fmt.Errorf("%w: %v", ErrDuplicate, c)
		}
		seen[c] = true
	}
	out := make([]Shot, len(cells))
	for i, c := range cells {
		r, ship, _ := target.Fire(c) // checked above
		out[i] = Shot{Cell: c, Result: r, Ship: ship}
	}
	g.shots[player] += len(cells)
	if target.Afloat() == 0 {
		g.winner = player
	} else {
		g.turn = 1 - player
	}
	return out, nil
}
