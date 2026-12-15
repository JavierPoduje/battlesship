package bot

import (
	"math/rand/v2"
	"testing"

	"github.com/JavierPoduje/battlesship/internal/game"
)

// Mean shots to sink a random fleet must sit in the bands of plan §4.4.
// The full 10k-game numbers are in docs/bots.md (cmd/botbench).
func TestStrengthBands(t *testing.T) {
	const games = 400
	for _, c := range []struct {
		bot    Bot
		lo, hi float64
	}{
		{Dinghy{}, 90, 99},
		{Sonar{}, 48, 60},
		{Kraken{}, 35, 50},
	} {
		r := rand.New(rand.NewPCG(7, 7))
		total := 0
		for range games {
			total += ShotsToSink(c.bot, game.RandomLayout(r), r)
		}
		mean := float64(total) / games
		t.Logf("%s: %.1f", c.bot.Name(), mean)
		if mean < c.lo || mean > c.hi {
			t.Errorf("%s mean %.1f shots, want %v–%v", c.bot.Name(), mean, c.lo, c.hi)
		}
	}
}

// Every bot finishes legal games in both modes; Kraken beats Dinghy.
func TestPlay(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 8))
	for _, mode := range []game.Mode{game.Classic, game.Salvo} {
		for _, a := range All {
			for _, b := range All {
				Play(mode, [2]Bot{a, b}, r)
			}
		}
		wins := 0
		for range 50 {
			if Play(mode, [2]Bot{Dinghy{}, Kraken{}}, r) == 1 {
				wins++
			}
		}
		if wins < 45 {
			t.Errorf("%v: kraken beat dinghy %d/50 times", mode, wins)
		}
	}
}

func TestPlacementsValid(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 9))
	for _, b := range All {
		for range 100 {
			if err := b.Place(r).Validate(); err != nil {
				t.Fatalf("%s placed an invalid fleet: %v", b.Name(), err)
			}
		}
	}
}
