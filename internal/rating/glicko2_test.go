package rating

import (
	"math"
	"testing"
)

// Glickman's worked example: a 1500/200 player beats a 1400/30 player and
// loses to 1550/100 and 1700/300. The paper prints μ' = -0.2069 and
// φ' = 0.8722 (4 decimals) and converts those rounded values to
// 1464.06 / 151.52; unrounded, the same math gives 1464.0507 / 151.5165 /
// σ' 0.059996. So: the Glicko-2-scale values must match the paper to its 4
// printed decimals, and the 1500-scale values to within that rounding.
func TestGlickmanExample(t *testing.T) {
	got := Update(Rating{R: 1500, RD: 200, Vol: 0.06}, []Result{
		{Opp: Rating{R: 1400, RD: 30}, Score: 1},
		{Opp: Rating{R: 1550, RD: 100}, Score: 0},
		{Opp: Rating{R: 1700, RD: 300}, Score: 0},
	})
	for _, c := range []struct {
		name      string
		got, want float64
		tol       float64
	}{
		{"μ'", (got.R - 1500) / scale, -0.2069, 0.00005},
		{"φ'", got.RD / scale, 0.8722, 0.00005},
		{"rating", got.R, 1464.06, 0.01},
		{"RD", got.RD, 151.52, 0.01},
		{"volatility", got.Vol, 0.05999, 0.00001},
	} {
		if math.Abs(c.got-c.want) > c.tol {
			t.Errorf("%s = %.5f, want %.5f", c.name, c.got, c.want)
		}
	}
}

func TestUpdate(t *testing.T) {
	a, b := Default, Default
	a2 := Update(a, []Result{{Opp: b, Score: 1}})
	b2 := Update(b, []Result{{Opp: a, Score: 0}})
	if a2.R <= 1500 || b2.R >= 1500 || math.Abs((a2.R-1500)+(b2.R-1500)) > 1e-9 {
		t.Fatalf("equal players, one game: %+v %+v", a2, b2)
	}
	if a2.RD >= a.RD {
		t.Fatalf("RD did not shrink after a game: %v", a2.RD)
	}
	if idle := Update(Rating{R: 1600, RD: 50, Vol: 0.06}, nil); idle.R != 1600 || idle.RD <= 50 {
		t.Fatalf("idle period: %+v", idle)
	}
	if capped := Update(Default, nil); capped.RD != Default.RD {
		t.Fatalf("RD above the cap: %v", capped.RD)
	}
}

// New players converge: ten games against a settled opponent take RD under
// the provisional threshold (ADR 0002: "within ~10 games").
func TestProvisionalConverges(t *testing.T) {
	p, opp := Default, Rating{R: 1500, RD: 60, Vol: 0.06}
	for i := range 10 {
		if !p.Provisional() {
			t.Logf("settled after %d games", i)
			return
		}
		p = Update(p, []Result{{Opp: opp, Score: float64(i % 2)}})
	}
	if p.Provisional() {
		t.Fatalf("still provisional after 10 games: %+v", p)
	}
}
