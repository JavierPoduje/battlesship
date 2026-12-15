package proto

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/JavierPoduje/battlesship/internal/game"
)

func TestEveryMessageRoundTrips(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range append(append([]Message{}, ServerMessages...), ClientMessages...) {
		if seen[m.Type()] {
			t.Fatalf("duplicate type %q", m.Type())
		}
		seen[m.Type()] = true
		env := Encode(7, m)
		raw, _ := json.Marshal(env)
		var back Envelope
		if err := json.Unmarshal(raw, &back); err != nil {
			t.Fatal(err)
		}
		got, err := Decode(back)
		if err != nil {
			t.Fatalf("%s: %v", m.Type(), err)
		}
		if !reflect.DeepEqual(got, m) {
			t.Fatalf("%s: %#v != %#v", m.Type(), got, m)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		env  Envelope
		want error
	}{
		"old version":   {Envelope{V: 0, T: "ping"}, ErrVersion},
		"unknown type":  {Envelope{V: Version, T: "launch.nukes"}, ErrType},
		"unknown field": {Envelope{V: Version, T: "fire", D: json.RawMessage(`{"cells":["A1"],"cheat":true}`)}, nil},
		"wrong shape":   {Envelope{V: Version, T: "fire", D: json.RawMessage(`{"cells":"A1"}`)}, nil},
	} {
		_, err := Decode(tc.env)
		if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestLayoutRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	for range 200 {
		l := game.RandomLayout(r)
		wire := FromLayout(l)
		r.Shuffle(len(wire), func(i, j int) { wire[i], wire[j] = wire[j], wire[i] }) // any order
		got, err := ToLayout(wire)
		if err != nil || got != l {
			t.Fatalf("%v → %v: %v", l, got, err)
		}
	}
	good := FromLayout(game.RandomLayout(r))
	for name, mutate := range map[string]func([]Ship) []Ship{
		"too few":   func(s []Ship) []Ship { return s[:4] },
		"duplicate": func(s []Ship) []Ship { s[1] = s[0]; return s },
		"bad kind":  func(s []Ship) []Ship { s[0].Kind = "rowboat"; return s },
		"bad dir":   func(s []Ship) []Ship { s[0].Dir = "d"; return s },
		"bad cell":  func(s []Ship) []Ship { s[0].Bow = "K1"; return s },
		"off board": func(s []Ship) []Ship { s[0] = Ship{Kind: "carrier", Bow: "H1", Dir: "h"}; return s },
	} {
		if _, err := ToLayout(mutate(append([]Ship(nil), good...))); !errors.Is(err, ErrLayout) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
