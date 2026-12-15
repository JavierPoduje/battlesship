// Package bot holds the three computer opponents. A bot sees only what a
// player sees (game.View), so it cannot cheat. Games against bots are never
// rated.
package bot

import (
	"math/rand/v2"
	"sort"

	"github.com/JavierPoduje/battlesship/internal/game"
)

// Bot is a computer player.
type Bot interface {
	// Name is the bot's callsign.
	Name() string
	// Place returns a valid layout.
	Place(r *rand.Rand) game.Layout
	// Fire returns n distinct cells marked Unknown in v. n never exceeds
	// the number of Unknown cells.
	Fire(v *game.View, n int, r *rand.Rand) []game.Cell
}

// All lists the bots, weakest first.
var All = []Bot{Dinghy{}, Sonar{}, Kraken{}}

// pick returns the n Unknown cells with the highest score, breaking ties at
// random. Every bot is a scoring function plus pick, which is what makes a
// Salvo volley the same code as a Classic shot.
func pick(v *game.View, score *[game.Cells]float64, n int, r *rand.Rand) []game.Cell {
	cells := make([]game.Cell, 0, game.Cells)
	for _, i := range r.Perm(game.Cells) {
		if v.Marks[i] == game.Unknown {
			cells = append(cells, game.Cell(i))
		}
	}
	sort.SliceStable(cells, func(i, j int) bool { return score[cells[i]] > score[cells[j]] })
	return cells[:n]
}

// sight is what every smart bot derives from a view: which hits belong to
// ships not yet sunk, which cells are spoken for by sunk ships, and which
// ships are still out there.
type sight struct {
	open    [game.Cells]bool // struck, ship not yet sunk
	settled [game.Cells]bool // part of a sunk ship
	left    []game.Kind      // ships not yet sunk
	anyOpen bool
}

func see(v *game.View) sight {
	var s sight
	sunk := [game.NumKinds]bool{}
	for _, ship := range v.Sunk {
		sunk[ship.Kind] = true
		cells, _ := ship.Cells()
		for _, c := range cells {
			s.settled[c] = true
		}
	}
	for k := range game.Kind(game.NumKinds) {
		if !sunk[k] {
			s.left = append(s.left, k)
		}
	}
	for c := range game.Cell(game.Cells) {
		if v.Marks[c] == game.Struck && !s.settled[c] {
			s.open[c] = true
			s.anyOpen = true
		}
	}
	return s
}

// Dinghy fires uniformly at random. Expected about 95 shots to sink a fleet.
type Dinghy struct{}

// Name implements Bot.
func (Dinghy) Name() string { return "dinghy" }

// Place implements Bot.
func (Dinghy) Place(r *rand.Rand) game.Layout { return game.RandomLayout(r) }

// Fire implements Bot.
func (Dinghy) Fire(v *game.View, n int, r *rand.Rand) []game.Cell {
	var flat [game.Cells]float64
	return pick(v, &flat, n, r)
}

// Sonar hunts on a parity grid and, after a hit, targets the neighbours,
// following the line once two hits show the ship's orientation.
type Sonar struct{}

// Name implements Bot.
func (Sonar) Name() string { return "sonar" }

// Place implements Bot.
func (Sonar) Place(r *rand.Rand) game.Layout { return game.RandomLayout(r) }

var dirs = [4][2]int{{0, 1}, {1, 0}, {0, -1}, {-1, 0}}

// Fire implements Bot.
func (Sonar) Fire(v *game.View, n int, r *rand.Rand) []game.Cell {
	s := see(v)
	shortest := game.Size
	for _, k := range s.left {
		shortest = min(shortest, k.Len())
	}
	var score [game.Cells]float64
	for c := range game.Cell(game.Cells) {
		if (c.Row()+c.Col())%shortest == 0 {
			score[c] = 1 // hunt: the smallest ship left must cross this grid
		}
		if !s.open[c] {
			continue
		}
		for _, d := range dirs {
			next, ok := step(c, d, 1)
			if !ok || v.Marks[next] != game.Unknown {
				continue
			}
			score[next] = max(score[next], 2) // target: next to a hit
			if back, ok := step(c, d, -1); ok && s.open[back] {
				score[next] = 3 // two hits in a line: keep going along it
			}
		}
	}
	return pick(v, &score, n, r)
}

func step(c game.Cell, d [2]int, k int) (game.Cell, bool) {
	r, col := c.Row()+k*d[0], c.Col()+k*d[1]
	if r < 0 || r >= game.Size || col < 0 || col >= game.Size {
		return 0, false
	}
	return game.At(r, col), true
}

// Kraken shoots the cell most likely to hold a ship: it counts every legal
// placement of every ship still afloat that agrees with the view. With an
// unsunk hit on the board it counts only placements through hits, weighted
// steeply by how many hits they explain.
type Kraken struct{}

// Name implements Bot.
func (Kraken) Name() string { return "kraken" }

// Fire implements Bot.
func (Kraken) Fire(v *game.View, n int, r *rand.Rand) []game.Cell {
	d := Density(v)
	return pick(v, &d, n, r)
}

// hitWeight is how much more a placement through one more open hit counts.
const hitWeight = 25

// Density is Kraken's map of where ships are likely to be, from what the
// shooter can see. Spectators of Kraken's games are shown it.
func Density(v *game.View) [game.Cells]float64 {
	s := see(v)
	var d [game.Cells]float64
	for _, k := range s.left {
		for bow := range game.Cell(game.Cells) {
			for dir := range game.Vertical + 1 {
				cells, ok := game.Ship{Kind: k, Bow: bow, Dir: dir}.Cells()
				if !ok {
					continue
				}
				w, hits := 1.0, 0
				for _, c := range cells {
					switch {
					case v.Marks[c] == game.Missed || s.settled[c]:
						w = 0
					case s.open[c]:
						hits++
						w *= hitWeight
					}
				}
				if w == 0 || (s.anyOpen && hits == 0) {
					continue
				}
				for _, c := range cells {
					d[c] += w
				}
			}
		}
	}
	return d
}

// placementTries is how many random layouts Kraken compares when placing.
const placementTries = 64

// emptyDensity is how likely each cell is to hold a ship on an empty board:
// high in the middle, low on the edges.
var emptyDensity = Density(&game.View{})

// Place picks, among a handful of random layouts, the one sitting on the
// least likely cells, so density shooters (Kraken itself, and people who
// shoot the middle first) find it late.
func (Kraken) Place(r *rand.Rand) game.Layout {
	var best game.Layout
	bestScore := -1.0
	for range placementTries {
		l := game.RandomLayout(r)
		score := 0.0
		for _, s := range l {
			cells, _ := s.Cells()
			for _, c := range cells {
				score += emptyDensity[c]
			}
		}
		if bestScore < 0 || score < bestScore {
			best, bestScore = l, score
		}
	}
	return best
}
