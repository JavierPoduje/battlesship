package og

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/JavierPoduje/battlesship/internal/proto"
)

func TestImages(t *testing.T) {
	r := proto.Replay{
		Mode: "classic", Rated: true, Seats: [2]proto.Seat{{Label: "kestrel"}, {Label: "vexer"}},
		Result: proto.Result{Winner: 0, Reason: "sunk", Reveal: [2]proto.Reveal{
			{Layout: []proto.Ship{{Kind: "carrier", Bow: "A1", Dir: "h"}}}, {Layout: []proto.Ship{{Kind: "destroyer", Bow: "J9", Dir: "v"}}},
		}},
		Volleys: []proto.ReplayVolley{{Player: 0, Shots: []proto.Shot{{Cell: "J9", Result: "hit"}}}, {Player: 1, Shots: []proto.Shot{{Cell: "E5", Result: "miss"}}}},
	}
	p := proto.Profile{Handle: "kestrel", Pools: []proto.PoolStats{{Pool: "classic", Rating: 1773, Wins: 28, Losses: 11, Rank: 2}}, Games: 40, Placement: make([]int, 100)}
	p.Placement[44] = 9
	for name, render := range map[string]func() ([]byte, error){"game": func() ([]byte, error) { return Game(r) }, "profile": func() ([]byte, error) { return Profile(p) }} {
		b, err := render()
		if err != nil {
			t.Fatal(name, err)
		}
		if dir := os.Getenv("OG_OUT"); dir != "" { // to look at them
			_ = os.WriteFile(filepath.Join(dir, name+".png"), b, 0o600)
		}
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() != W || img.Bounds().Dy() != H {
			t.Fatalf("%s: %v %v", name, err, img.Bounds())
		}
	}
}
