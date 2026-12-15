package store

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/rating"
)

// Store is what both implementations share in these tests.
type testStore interface {
	CreateAccount(context.Context, string) (string, error)
	Append(context.Context, *match.State, []match.Event) error
	Finish(context.Context, *match.State, match.Event) (match.End, error)
	Rating(context.Context, string, game.Mode) (rating.Rating, error)
	Live(context.Context) ([]string, error)
	Events(context.Context, string) ([]match.Event, error)
}

func stores(t *testing.T) map[string]testStore {
	out := map[string]testStore{"memory": NewMemory()}
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Log("TEST_DATABASE_URL unset: Postgres not tested (CI sets it)")
		return out
	}
	ctx := context.Background()
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate twice: %v", err)
	}
	pg, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pg.Close)
	out["postgres"] = pg
	return out
}

// epoch is when test games start: accounts made now are old enough to be
// rated by then (MinAccountAge).
var epoch = time.Now().Add(MinAccountAge + time.Hour).Truncate(time.Second)

// play runs a match to the end through the store, as the actor would. Games
// with consecutive seeds are a day apart, clear of the pair limit.
func play(t *testing.T, st testStore, cfg match.Config, seed uint64) *match.Core {
	t.Helper()
	return playAt(t, st, cfg, seed, epoch.Add(time.Duration(seed)*25*time.Hour), -1)
}

// playAt plays a match starting at `now`; with resignAt >= 0 the side to
// move resigns after that many volleys.
func playAt(t *testing.T, st testStore, cfg match.Config, seed uint64, now time.Time, resignAt int) *match.Core {
	t.Helper()
	ctx := context.Background()
	r := rand.New(rand.NewPCG(seed, seed))
	c := match.New(cfg, now, r)
	persist := func(evs []match.Event) {
		// Finished is always last; everything before it goes in first.
		rest := evs
		if n := len(evs); n > 0 && evs[n-1].Kind == match.Finished {
			rest = evs[:n-1]
		}
		if len(rest) > 0 {
			if err := st.Append(ctx, c.S, rest); err != nil {
				t.Fatalf("append: %v", err)
			}
		}
		if len(rest) < len(evs) {
			end, err := st.Finish(ctx, c.S, evs[len(evs)-1])
			if err != nil {
				t.Fatalf("finish: %v", err)
			}
			c.SetEnd(end)
		}
	}
	persist([]match.Event{c.Log[0].Event})
	for p := range 2 {
		evs, err := c.Place(now, p, nil)
		if err != nil {
			t.Fatal(err)
		}
		persist(evs)
	}
	for volleys := 0; c.S.Phase == match.Battle; volleys++ {
		now = now.Add(time.Second)
		p := c.S.Game.Turn()
		if volleys == resignAt {
			evs, err := c.Resign(now, p)
			if err != nil {
				t.Fatal(err)
			}
			persist(evs)
			break
		}
		var cells []game.Cell
		for _, i := range r.Perm(game.Cells) {
			if !c.S.Game.Board(1 - p).Shot(game.Cell(i)) {
				cells = append(cells, game.Cell(i))
			}
		}
		evs, err := c.Fire(now, p, cells[:c.S.Game.Volley()])
		if err != nil {
			t.Fatal(err)
		}
		persist(evs)
	}
	return c
}

func TestStores(t *testing.T) {
	ctx := context.Background()
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) {
			a, err := st.CreateAccount(ctx, "kestrel-"+name+time.Now().Format("150405.000000"))
			if err != nil {
				t.Fatal(err)
			}
			b, _ := st.CreateAccount(ctx, "vexer-"+name+time.Now().Format("150405.000000"))
			mem := NewMemory() // the reference: same games, rated in memory
			mem.accounts[a], mem.accounts[b] = &Account{ID: a}, &Account{ID: b}
			for i := range 6 {
				cfg := match.Config{
					ID: name[:1] + time.Now().Format("150405.000000") + string(rune('a'+i)), Mode: game.Mode(i % 2),
					TC: clock.Blitz, Rated: true,
					Seats: [2]match.Seat{{Player: a, Label: "kestrel", Client: "ssh"}, {Player: b, Label: "vexer", Client: "web"}},
				}
				c := play(t, st, cfg, uint64(i+1))
				ref := play(t, mem, cfg, uint64(i+1))
				if c.S.End.Deltas != ref.S.End.Deltas {
					t.Fatalf("game %d deltas %v, reference %v", i, c.S.End.Deltas, ref.S.End.Deltas)
				}
				stored, err := st.Events(ctx, cfg.ID)
				if err != nil {
					t.Fatal(err)
				}
				folded, err := match.Fold(stored)
				if err != nil {
					t.Fatalf("fold stored events: %v", err)
				}
				if folded.Hash() != c.S.Hash() {
					t.Fatal("stored events fold to a different state")
				}
				if folded.End.Deltas != c.S.End.Deltas {
					t.Fatal("stored Finished event lost the deltas")
				}
				live, _ := st.Live(ctx)
				for _, id := range live {
					if id == cfg.ID {
						t.Fatal("finished match still listed live")
					}
				}
			}
			for _, p := range []string{a, b} {
				for _, pool := range []game.Mode{game.Classic, game.Salvo} {
					got, _ := st.Rating(ctx, p, pool)
					want := mem.Recompute()[key(p, pool)]
					if got != want {
						t.Fatalf("%s %v: stored %+v, recomputed %+v", p, pool, got, want)
					}
				}
			}
		})
	}
}

func TestUnratedForGuests(t *testing.T) {
	m := NewMemory()
	cfg := match.Config{
		ID: "GUESTGAM", Mode: game.Classic, TC: clock.Rapid, Rated: true,
		Seats: [2]match.Seat{{Player: "guest:x", Label: "g", Client: "web"}, {Player: "bot:kraken", Label: "kraken", Client: "bot"}},
	}
	c := play(t, m, cfg, 1)
	if c.S.End.Deltas != [2]int{} || len(m.Finished) != 0 {
		t.Fatal("a guest/bot game moved ratings")
	}
}

func TestClaim(t *testing.T) {
	ctx := context.Background()
	type claimer interface {
		Claim(context.Context, string, string, string) (string, error)
		AccountByKey(context.Context, string) (string, string, bool, error)
	}
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) {
			c := st.(claimer)
			suffix := time.Now().Format("150405.000000")
			handle, fp := "cl"+suffix[:6]+suffix[7:10], "SHA256:test"+suffix
			if _, _, ok, _ := c.AccountByKey(ctx, fp); ok {
				t.Fatal("unknown key found")
			}
			id, err := c.Claim(ctx, handle, fp, "ssh-ed25519 AAAA")
			if err != nil {
				t.Fatal(err)
			}
			gotID, gotHandle, ok, err := c.AccountByKey(ctx, fp)
			if err != nil || !ok || gotID != id || gotHandle != handle {
				t.Fatalf("lookup: %v %v %v %v", gotID, gotHandle, ok, err)
			}
			if _, err := c.Claim(ctx, handle, fp+"x", ""); !errors.Is(err, auth.ErrCallsignTaken) {
				t.Fatalf("taken callsign: %v", err)
			}
			if _, err := c.Claim(ctx, handle+"x", fp, ""); !errors.Is(err, ErrKeyLinked) {
				t.Fatalf("linked key: %v", err)
			}
		})
	}
}
