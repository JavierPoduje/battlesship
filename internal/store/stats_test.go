package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/rating"
)

// statStore is the public-record surface both stores implement.
type statStore interface {
	testStore
	Leaderboard(context.Context, game.Mode) (proto.Leaderboard, error)
	Profile(context.Context, string) (proto.Profile, error)
	Replay(context.Context, string) (proto.Replay, error)
}

// played is the test's own record of a game, taken from the live core.
type played struct {
	id     string
	pool   game.Mode
	seats  [2]int // account indexes
	labels [2]string
	rated  bool // what the test expects, by its own anti-farming count
	end    match.End
	at     time.Time
	shots  [2][]game.Shot
	fleets [2]game.Layout
	placed [2]bool
}

// TestSeededScenario is Phase 6's exit check: 50 accounts play 500 games
// (mostly ranked, some resigned, some repeat pairings past the daily
// limit), and the leaderboards and profiles each store serves must match a
// recomputation that never reads the store.
func TestSeededScenario(t *testing.T) {
	ctx := context.Background()
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ss := st.(statStore)
			run := fmt.Sprintf("q%06d", time.Now().UnixNano()%1_000_000)
			const n, games = 50, 500
			ids, handles := make([]string, n), make([]string, n)
			for i := range n {
				handles[i] = fmt.Sprintf("%s%02d", run, i)
				id, err := st.CreateAccount(ctx, handles[i])
				if err != nil {
					t.Fatal(err)
				}
				ids[i] = id
			}
			r := rand.New(rand.NewPCG(42, 42))
			var log []played
			for g := range games {
				a := r.IntN(n)
				b := (a + 1 + r.IntN(n-1)) % n
				if g%50 >= 45 { // runs of rematches: past the daily limit for a pair
					a, b = log[len(log)-1].seats[1], log[len(log)-1].seats[0]
				}
				pool := game.Classic
				if r.IntN(5) == 0 {
					pool = game.Salvo
				}
				cfg := match.Config{
					ID: fmt.Sprintf("%s-%03d", run, g), Mode: pool, TC: clock.Blitz, Rated: g%10 != 9,
					Seats: [2]match.Seat{{Player: ids[a], Label: handles[a], Client: "ssh"}, {Player: ids[b], Label: handles[b], Client: "web"}},
				}
				resign := -1
				if r.IntN(8) == 0 {
					resign = 4 + r.IntN(30)
				}
				start := epoch.Add(time.Duration(g) * 20 * time.Minute)
				c := playAt(t, st, cfg, uint64(g+1000), start, resign)
				log = append(log, played{
					id: cfg.ID, pool: pool, seats: [2]int{a, b}, labels: [2]string{handles[a], handles[b]},
					end: *c.S.End, at: c.S.LastAt, shots: c.S.Shots, fleets: c.S.Layouts, placed: c.S.Placed,
				})
			}

			// The recomputation: anti-farming, Glicko-2, standings.
			type stand struct {
				r                   rating.Rating
				games, wins, losses int
				hist                []proto.RatingPoint
			}
			stands := map[game.Mode]map[int]*stand{game.Classic: {}, game.Salvo: {}}
			get := func(pool game.Mode, i int) *stand {
				if stands[pool][i] == nil {
					stands[pool][i] = &stand{r: rating.Default}
				}
				return stands[pool][i]
			}
			var deltas [][2]int
			farmed := 0
			for i := range log {
				g := &log[i]
				pair := 0
				for _, h := range log[:i] {
					same := h.seats == g.seats || h.seats == [2]int{g.seats[1], g.seats[0]}
					if same && h.rated && h.at.After(g.at.Add(-24*time.Hour)) {
						pair++
					}
				}
				g.rated = i%10 != 9 && g.end.Reason != "abort" && g.end.Winner >= 0 && pair < PairLimit
				if i%10 != 9 && pair >= PairLimit {
					farmed++
				}
				d := [2]int{}
				if g.rated {
					x, y := get(g.pool, g.seats[0]), get(g.pool, g.seats[1])
					before := [2]rating.Rating{x.r, y.r}
					score := [2]float64{}
					score[g.end.Winner] = 1
					after := [2]rating.Rating{
						rating.Update(before[0], []rating.Result{{Opp: before[1], Score: score[0]}}),
						rating.Update(before[1], []rating.Result{{Opp: before[0], Score: score[1]}}),
					}
					for p, s := range []*stand{x, y} {
						s.r = after[p]
						s.games++
						if p == g.end.Winner {
							s.wins++
						} else {
							s.losses++
						}
						s.hist = append(s.hist, proto.RatingPoint{At: g.at.UnixMilli(), Rating: int(math.Round(after[p].R))})
						d[p] = int(math.Round(after[p].R)) - int(math.Round(before[p].R))
					}
				}
				deltas = append(deltas, d)
				if g.end.Rated != g.rated {
					t.Fatalf("game %d: store rated=%v, recomputation says %v (pair count %d)", i, g.end.Rated, g.rated, pair)
				}
				if g.end.Deltas != d {
					t.Fatalf("game %d: deltas %v, recomputed %v", i, g.end.Deltas, d)
				}
			}

			if farmed < 20 {
				t.Fatalf("only %d games hit the pair limit: the scenario does not exercise it", farmed)
			}

			// Leaderboards. The Postgres database is shared with earlier
			// runs, so only this run's rows are compared, in order.
			listed := 0
			for _, pool := range []game.Mode{game.Classic, game.Salvo} {
				var want []proto.LeaderRow
				for i, s := range stands[pool] {
					if s.r.RD < rating.ProvisionalRD && s.games >= LeaderMinGames {
						want = append(want, proto.LeaderRow{
							Handle: handles[i], Rating: int(math.Round(s.r.R)), RD: int(math.Round(s.r.RD)),
							Games: s.games, Wins: s.wins, Losses: s.losses,
						})
					}
				}
				slices.SortFunc(want, func(a, b proto.LeaderRow) int {
					return cmp.Or(cmp.Compare(get(pool, idx(handles, b.Handle)).r.R, get(pool, idx(handles, a.Handle)).r.R),
						cmp.Compare(b.Games, a.Games), cmp.Compare(a.Handle, b.Handle))
				})
				lb, err := ss.Leaderboard(ctx, pool)
				if err != nil {
					t.Fatal(err)
				}
				var got []proto.LeaderRow
				last := 0
				for _, row := range lb.Rows {
					if row.Rank <= last {
						t.Fatalf("ranks out of order: %d after %d", row.Rank, last)
					}
					last = row.Rank
					if strings.HasPrefix(row.Handle, run) {
						row.Rank = 0
						got = append(got, row)
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%v leaderboard:\n got %+v\nwant %+v", pool, got, want)
				}
				listed += len(want)
			}
			if listed < 10 {
				t.Fatalf("only %d players listed: the scenario does not exercise the leaderboard", listed)
			}

			// Profiles, for every account.
			for i := range n {
				got, err := ss.Profile(ctx, strings.ToUpper(handles[i])) // callsigns are case-insensitive
				if err != nil {
					t.Fatal(err)
				}
				want := proto.Profile{
					Handle: handles[i], Since: got.Since, Pools: []proto.PoolStats{},
					FirstShots: make([]int, game.Cells), Placement: make([]int, game.Cells), Recent: []proto.GameLine{},
				}
				for _, pool := range []game.Mode{game.Classic, game.Salvo} {
					s := stands[pool][i]
					if s == nil {
						continue
					}
					lb, _ := ss.Leaderboard(ctx, pool)
					want.Pools = append(want.Pools, proto.PoolStats{
						Pool: pool.String(), Rating: int(math.Round(s.r.R)), RD: int(math.Round(s.r.RD)), Provisional: s.r.RD > rating.ProvisionalRD,
						Rank: rankOf(lb, handles[i]), Games: s.games, Wins: s.wins, Losses: s.losses, History: s.hist,
					})
				}
				var shots, hits, wins, winShots int
				for j := len(log) - 1; j >= 0; j-- { // newest first
					g := log[j]
					me := slices.Index(g.seats[:], i)
					if me < 0 {
						continue
					}
					if len(want.Recent) < 20 {
						res := "loss"
						if g.end.Winner == me {
							res = "win"
						}
						want.Recent = append(want.Recent, proto.GameLine{
							ID: g.id, Pool: g.pool.String(), Rated: g.rated, Opponent: g.labels[1-me], Result: res,
							Reason: g.end.Reason, Delta: deltas[j][me], Shots: len(g.shots[me]), At: g.at.UnixMilli(),
						})
					}
					want.Games++
					for _, sh := range g.shots[me] {
						shots++
						if sh.Result != game.Miss {
							hits++
						}
					}
					if len(g.shots[me]) > 0 {
						want.FirstShots[g.shots[me][0].Cell]++
					}
					for _, ship := range g.fleets[me] {
						cells, _ := ship.Cells()
						for _, c := range cells {
							want.Placement[c]++
						}
					}
					if g.end.Winner == me && g.end.Reason == "sunk" {
						wins++
						winShots += len(g.shots[me])
					}
				}
				if shots > 0 {
					want.Accuracy = int(math.Round(100 * float64(hits) / float64(shots)))
				}
				if wins > 0 {
					want.ShotsToWin = math.Round(10*float64(winShots)/float64(wins)) / 10
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("profile %s:\n got %+v\nwant %+v", handles[i], got, want)
				}
			}

			// A replay reveals both fleets and every shot, in order.
			g := log[len(log)-1]
			rp, err := ss.Replay(ctx, g.id)
			if err != nil {
				t.Fatal(err)
			}
			var fired [2]int
			for _, v := range rp.Volleys {
				fired[v.Player] += len(v.Shots)
			}
			if fired != [2]int{len(g.shots[0]), len(g.shots[1])} || rp.Result.Winner != g.end.Winner ||
				!reflect.DeepEqual(rp.Result.Reveal[1].Layout, proto.FromLayout(g.fleets[1])) {
				t.Fatalf("replay %+v", rp)
			}
			if _, err := ss.Profile(ctx, "nobody-here"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("unknown profile: %v", err)
			}
		})
	}
}

func idx(xs []string, x string) int { return slices.Index(xs, x) }

// A live game has no replay: it would show the fleets.
func TestNoReplayWhileLive(t *testing.T) {
	ctx := context.Background()
	m := NewMemory()
	cfg := match.Config{
		ID: "live1", Mode: game.Classic, TC: clock.Blitz,
		Seats: [2]match.Seat{{Player: "guest:a", Label: "a", Client: "ssh"}, {Player: "guest:b", Label: "b", Client: "web"}},
	}
	c := match.New(cfg, epoch, rand.New(rand.NewPCG(1, 1)))
	if err := m.Append(ctx, c.S, []match.Event{c.Log[0].Event}); err != nil {
		t.Fatal(err)
	}
	for p := range 2 {
		evs, _ := c.Place(epoch, p, nil)
		if err := m.Append(ctx, c.S, evs); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Replay(ctx, "live1"); !errors.Is(err, match.ErrLive) {
		t.Fatalf("live replay: %v", err)
	}
	if _, err := m.Replay(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing replay: %v", err)
	}
}
