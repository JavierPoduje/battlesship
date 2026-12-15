package bot

import (
	"math/rand/v2"

	"github.com/JavierPoduje/battlesship/internal/game"
)

// ShotsToSink is how many shots b needs to sink layout l alone, one shot at
// a time. It is the bots' strength measure in docs/bots.md.
func ShotsToSink(b Bot, l game.Layout, r *rand.Rand) int {
	board := game.NewBoard(l)
	for shots := 1; ; shots++ {
		v := board.View()
		c := b.Fire(&v, 1, r)[0]
		if _, _, err := board.Fire(c); err != nil {
			panic(b.Name() + " fired an illegal shot: " + err.Error())
		}
		if board.Afloat() == 0 {
			return shots
		}
	}
}

// Play runs a whole game between two bots, each placing its own fleet;
// players[0] fires first. It returns the winner's index.
func Play(mode game.Mode, players [2]Bot, r *rand.Rand) int {
	g, err := game.NewGame(mode, players[0].Place(r), players[1].Place(r))
	if err != nil {
		panic(err)
	}
	for {
		if w, over := g.Winner(); over {
			return w
		}
		p := g.Turn()
		v := g.Board(1 - p).View()
		if _, err := g.Fire(p, players[p].Fire(&v, g.Volley(), r)); err != nil {
			panic(players[p].Name() + ": " + err.Error())
		}
	}
}
