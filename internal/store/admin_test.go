package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type moderationStore interface {
	identityStore
	IsAdmin(context.Context, string) (bool, error)
	SetBanned(context.Context, string, bool) (string, error)
	AccountID(context.Context, string) (string, error)
	FileReport(context.Context, string, string, string) error
	OpenReports(context.Context) ([]Report, error)
	ResolveReport(context.Context, int64) error
}

var (
	_ moderationStore = (*Memory)(nil)
	_ moderationStore = (*Postgres)(nil)
)

func TestModeration(t *testing.T) {
	ctx := context.Background()
	for name, st := range stores(t) {
		t.Run(name, func(t *testing.T) {
			s := st.(moderationStore)
			u := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
			mod, bad := "m"+u, "b"+u
			modID, err := s.Claim(ctx, mod, "SHA256:m"+u, "k")
			must(t, err)
			badID, err := s.Claim(ctx, bad, "SHA256:b"+u, "k")
			must(t, err)
			must(t, s.CreateSession(ctx, []byte("sess"+u), badID, "ua", time.Now().Add(time.Hour)))

			if ok, err := s.IsAdmin(ctx, modID); err != nil || ok {
				t.Fatalf("admin by default: %v %v", ok, err)
			}
			switch s := s.(type) {
			case *Memory:
				s.MakeAdmin(modID)
			case *Postgres:
				_, err := s.pool.Exec(ctx, "UPDATE accounts SET is_admin = true WHERE id = $1", modID)
				must(t, err)
			}
			if ok, err := s.IsAdmin(ctx, modID); err != nil || !ok {
				t.Fatalf("not admin after grant: %v %v", ok, err)
			}

			if id, err := s.AccountID(ctx, bad); err != nil || id != badID {
				t.Fatalf("AccountID: %q %v", id, err)
			}
			if _, err := s.AccountID(ctx, "nobody"+u); !errors.Is(err, ErrNotFound) {
				t.Fatalf("AccountID of nobody: %v", err)
			}

			must(t, s.FileReport(ctx, modID, bad, "spam"))
			if err := s.FileReport(ctx, modID, "nobody"+u, "x"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("report of nobody: %v", err)
			}
			rs, err := s.OpenReports(ctx)
			must(t, err)
			var mine *Report
			for i := range rs {
				if rs[i].Target == bad {
					mine = &rs[i]
				}
			}
			if mine == nil || mine.Reporter != mod || mine.Reason != "spam" {
				t.Fatalf("open reports: %+v", rs)
			}
			must(t, s.ResolveReport(ctx, mine.ID))
			if err := s.ResolveReport(ctx, mine.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("resolved twice: %v", err)
			}

			if id, err := s.SetBanned(ctx, bad, true); err != nil || id != badID {
				t.Fatalf("ban: %q %v", id, err)
			}
			if _, _, ok, _ := s.AccountByKey(ctx, "SHA256:b"+u); ok {
				t.Fatal("banned key signs in")
			}
			if _, _, ok, _ := s.SessionAccount(ctx, []byte("sess"+u)); ok {
				t.Fatal("banned browser session signs in")
			}
			if _, err := s.SetBanned(ctx, bad, false); err != nil {
				t.Fatal(err)
			}
			if _, _, ok, _ := s.AccountByKey(ctx, "SHA256:b"+u); !ok {
				t.Fatal("unbanned key does not sign in")
			}
			if _, err := s.SetBanned(ctx, "nobody"+u, true); !errors.Is(err, ErrNotFound) {
				t.Fatalf("ban nobody: %v", err)
			}
		})
	}
}
