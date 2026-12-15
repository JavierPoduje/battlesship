package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
)

// identityStore is the identity surface both stores implement.
type identityStore interface {
	testStore
	Claim(context.Context, string, string, string) (string, error)
	AccountByKey(context.Context, string) (string, string, bool, error)
	Account(context.Context, string) (Account, error)
	AccountByGitHub(context.Context, int64) (string, string, bool, error)
	CreateGitHubAccount(context.Context, string, int64) (string, error)
	SetGitHub(context.Context, string, int64) error
	Rename(context.Context, string, string) error
	AddKey(context.Context, string, string, string, string) error
	Keys(context.Context, string) ([]Key, error)
	DeleteKey(context.Context, string, string) error
	CreateSession(context.Context, []byte, string, string, time.Time) error
	SessionAccount(context.Context, []byte) (string, string, bool, error)
	Sessions(context.Context, string) ([]WebSession, error)
	DeleteSession(context.Context, string, string) error
	DeleteSessions(context.Context, string) error
	CreateLinkCode(context.Context, LinkCode) error
	PeekLinkCode(context.Context, string, string) (string, string, bool, error)
	ConsumeLinkCode(context.Context, string, string) (LinkCode, error)
	Export(context.Context, string) (Export, error)
	DeleteAccount(context.Context, string) error
}

var (
	_ identityStore = (*Memory)(nil)
	_ identityStore = (*Postgres)(nil)
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIdentity(t *testing.T) {
	ctx := context.Background()
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) {
			s := st.(identityStore)
			u := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
			handle, fp, fp2 := "id"+u, "SHA256:a"+u, "SHA256:b"+u
			gh := time.Now().UnixNano()

			id, err := s.Claim(ctx, handle, fp, "ssh-ed25519 AAAA one")
			must(t, err)
			if err := s.DeleteKey(ctx, id, fp); !errors.Is(err, ErrLastSignIn) {
				t.Fatalf("removed the only key: %v", err)
			}
			must(t, s.AddKey(ctx, id, fp2, "ssh-ed25519 BBBB two", "laptop"))
			must(t, s.AddKey(ctx, id, fp2, "ssh-ed25519 BBBB two", "laptop")) // again: no-op
			other, err := s.Claim(ctx, "o"+u, "SHA256:o"+u, "k")
			must(t, err)
			if err := s.AddKey(ctx, other, fp2, "k", ""); !errors.Is(err, ErrKeyLinked) {
				t.Fatalf("stole a key: %v", err)
			}
			keys, _ := s.Keys(ctx, id)
			if len(keys) != 2 || keys[1].Comment != "laptop" {
				t.Fatalf("keys %+v", keys)
			}
			must(t, s.DeleteKey(ctx, id, fp2))

			// GitHub
			must(t, s.SetGitHub(ctx, id, gh))
			if got, _, ok, _ := s.AccountByGitHub(ctx, gh); !ok || got != id {
				t.Fatal("github lookup")
			}
			if _, err := s.CreateGitHubAccount(ctx, "n"+u, gh); !errors.Is(err, ErrGitHubLinked) {
				t.Fatalf("github linked twice: %v", err)
			}
			if _, err := s.CreateGitHubAccount(ctx, handle, gh+1); !errors.Is(err, auth.ErrCallsignTaken) {
				t.Fatalf("taken handle: %v", err)
			}
			if err := s.Rename(ctx, id, "o"+u); !errors.Is(err, auth.ErrCallsignTaken) {
				t.Fatalf("renamed onto a taken callsign: %v", err)
			}
			handle = "r" + u
			must(t, s.Rename(ctx, id, handle))

			// Sessions
			h1, h2 := sha256.Sum256([]byte("one"+u)), sha256.Sum256([]byte("two"+u))
			must(t, s.CreateSession(ctx, h1[:], id, "Firefox", time.Now().Add(time.Hour)))
			must(t, s.CreateSession(ctx, h2[:], id, "Safari", time.Now().Add(time.Hour)))
			if got, gotHandle, ok, _ := s.SessionAccount(ctx, h1[:]); !ok || got != id || gotHandle != handle {
				t.Fatal("session lookup")
			}
			sess, _ := s.Sessions(ctx, id)
			if len(sess) != 2 {
				t.Fatalf("sessions %+v", sess)
			}
			if err := s.DeleteSession(ctx, other, hex.EncodeToString(h1[:])); !errors.Is(err, ErrNotFound) {
				t.Fatal("revoked someone else's session")
			}
			must(t, s.DeleteSession(ctx, id, hex.EncodeToString(h1[:])))
			if _, _, ok, _ := s.SessionAccount(ctx, h1[:]); ok {
				t.Fatal("revoked session still works")
			}
			must(t, s.DeleteSessions(ctx, id))
			if _, _, ok, _ := s.SessionAccount(ctx, h2[:]); ok {
				t.Fatal("sign out everywhere missed one")
			}

			// Link codes: single use, direction-bound, expiring.
			code := "C" + u[len(u)-6:]
			must(t, s.CreateLinkCode(ctx, LinkCode{Code: code, Direction: SSHToWeb, Account: id, Expires: time.Now().Add(2 * time.Minute)}))
			if acct, h, ok, _ := s.PeekLinkCode(ctx, code, SSHToWeb); !ok || acct != id || h != handle {
				t.Fatal("peek")
			}
			if _, err := s.ConsumeLinkCode(ctx, code, WebToSSH); !errors.Is(err, ErrNotFound) {
				t.Fatal("wrong direction consumed")
			}
			if c, err := s.ConsumeLinkCode(ctx, code, SSHToWeb); err != nil || c.Account != id {
				t.Fatalf("consume: %+v %v", c, err)
			}
			if _, err := s.ConsumeLinkCode(ctx, code, SSHToWeb); !errors.Is(err, ErrNotFound) {
				t.Fatal("consumed twice")
			}
			must(t, s.CreateLinkCode(ctx, LinkCode{Code: code + "X", Direction: WebToSSH, SessionHash: h1[:], Expires: time.Now().Add(-time.Second)}))
			if _, err := s.ConsumeLinkCode(ctx, code+"X", WebToSSH); !errors.Is(err, ErrNotFound) {
				t.Fatal("expired code consumed")
			}

			// A finished rated game against the other account, then export
			// and delete.
			must(t, s.CreateSession(ctx, h2[:], id, "Safari", time.Now().Add(time.Hour)))
			mid := strings.ToUpper(u[len(u)-8:])
			play(t, s, match.Config{ID: mid, Mode: game.Classic, TC: clock.Blitz, Rated: true, Seats: [2]match.Seat{
				{Player: id, Label: handle, Client: "ssh"}, {Player: other, Label: "o" + u, Client: "web"},
			}}, 7)
			x, err := s.Export(ctx, id)
			must(t, err)
			if x.Account.Handle != handle || len(x.Keys) != 1 || len(x.Sessions) != 1 || len(x.Matches) != 1 || len(x.Ratings) != 1 {
				t.Fatalf("export %+v", x)
			}
			must(t, s.DeleteAccount(ctx, id))
			if _, err := s.Account(ctx, id); !errors.Is(err, ErrNotFound) {
				t.Fatal("account survived")
			}
			if _, _, ok, _ := s.AccountByKey(ctx, fp); ok {
				t.Fatal("key survived")
			}
			if _, _, ok, _ := s.SessionAccount(ctx, h2[:]); ok {
				t.Fatal("session survived")
			}
			evs, err := s.Events(ctx, mid)
			must(t, err)
			if c := evs[0].Config; c.Seats[0].Label != DeletedCaptain || strings.Contains(fmt.Sprint(c), id) {
				t.Fatalf("game still names the player: %+v", c.Seats)
			}
			if pg, ok := s.(*Postgres); ok {
				noTrace(t, pg.pool, id, handle, fp, fmt.Sprint(gh))
			}
		})
	}
}

// noTrace scans every row of every table for the deleted account's id,
// callsign, key and GitHub id.
func noTrace(t *testing.T, pool *pgxpool.Pool, needles ...string) {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'goose_db_version'`)
	must(t, err)
	var tables []string
	for rows.Next() {
		var name string
		must(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	rows.Close()
	if len(tables) < 8 {
		t.Fatalf("only %d tables scanned", len(tables))
	}
	for _, table := range tables {
		for _, n := range needles {
			var hits int
			q := fmt.Sprintf(`SELECT count(*) FROM %q t WHERE row_to_json(t)::text ILIKE '%%' || $1 || '%%'`, table)
			must(t, pool.QueryRow(ctx, q, n).Scan(&hits))
			if hits > 0 {
				t.Errorf("%s still has %d row(s) containing %q", table, hits, n)
			}
		}
	}
}
