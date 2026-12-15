// Package rating is Glicko-2 (Glickman, "Example of the Glicko-2 system",
// 2012), with each game its own rating period as on Lichess. See
// docs/adr/0002-glicko2.md.
package rating

import "math"

// Rating is a player's Glicko-2 state on the familiar 1500 scale.
type Rating struct {
	R   float64 // rating
	RD  float64 // rating deviation
	Vol float64 // volatility σ
}

// System constants (ADR 0002).
const (
	Tau           = 0.5   // constrains volatility change
	ProvisionalRD = 110.0 // shown as "1544?" and kept off leaderboards above this
	scale         = 173.7178
	epsilon       = 1e-6
)

// Default is a new player's rating.
var Default = Rating{R: 1500, RD: 350, Vol: 0.06}

// Provisional reports whether the rating is still uncertain.
func (r Rating) Provisional() bool { return r.RD > ProvisionalRD }

// Result is one game in a rating period: the opponent's rating before the
// period and the score (1 win, 0.5 draw, 0 loss).
type Result struct {
	Opp   Rating
	Score float64
}

// Update returns p's rating after a period with these results. With no
// results only the deviation grows (step 6 of the paper).
func Update(p Rating, results []Result) Rating {
	mu, phi := (p.R-1500)/scale, p.RD/scale
	if len(results) == 0 {
		return Rating{R: p.R, RD: min(math.Sqrt(phi*phi+p.Vol*p.Vol)*scale, Default.RD), Vol: p.Vol}
	}

	// Steps 3 and 4: estimated variance v and improvement delta.
	var vInv, sum float64
	for _, res := range results {
		muj, phij := (res.Opp.R-1500)/scale, res.Opp.RD/scale
		g := 1 / math.Sqrt(1+3*phij*phij/(math.Pi*math.Pi))
		e := 1 / (1 + math.Exp(-g*(mu-muj)))
		vInv += g * g * e * (1 - e)
		sum += g * (res.Score - e)
	}
	v := 1 / vInv
	delta := v * sum

	// Step 5: new volatility by the Illinois algorithm.
	a := math.Log(p.Vol * p.Vol)
	f := func(x float64) float64 {
		ex := math.Exp(x)
		d := phi*phi + v + ex
		return ex*(delta*delta-phi*phi-v-ex)/(2*d*d) - (x-a)/(Tau*Tau)
	}
	A := a
	var B float64
	if delta*delta > phi*phi+v {
		B = math.Log(delta*delta - phi*phi - v)
	} else {
		k := 1.0
		for f(a-k*Tau) < 0 {
			k++
		}
		B = a - k*Tau
	}
	fA, fB := f(A), f(B)
	for math.Abs(B-A) > epsilon {
		C := A + (A-B)*fA/(fB-fA)
		fC := f(C)
		if fC*fB <= 0 {
			A, fA = B, fB
		} else {
			fA /= 2
		}
		B, fB = C, fC
	}
	vol := math.Exp(A / 2)

	// Steps 6 to 8.
	phiStar := math.Sqrt(phi*phi + vol*vol)
	phiNew := 1 / math.Sqrt(1/(phiStar*phiStar)+1/v)
	muNew := mu + phiNew*phiNew*sum
	return Rating{R: muNew*scale + 1500, RD: min(phiNew*scale, Default.RD), Vol: vol}
}
