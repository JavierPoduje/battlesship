package sshserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// Reports are filed by signed-in captains and handled by admins; to anyone
// else `admin` does not exist.
func TestAdminAndReports(t *testing.T) {
	old := sessionRate
	sessionRate = rate.Inf
	t.Cleanup(func() { sessionRate = old })
	ctx := context.Background()
	st := store.NewMemory()
	log := slog.New(slog.DiscardHandler)
	h := hub.New(hub.Options{Clock: clock.Real{}, Store: st, Logger: log})
	_, hostKey, _ := ed25519.GenerateKey(rand.Reader)
	pemBlock, _ := gossh.MarshalPrivateKey(hostKey, "")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	srv, err := New(Config{Addr: addr, HostKeyPEM: pem.EncodeToMemory(pemBlock), Logger: log, Hub: h, Accounts: st, Moderation: st})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ListenAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	// key makes a signer, and an account for it unless handle is empty.
	key := func(handle string) gossh.Signer {
		_, k, _ := ed25519.GenerateKey(rand.Reader)
		s, _ := gossh.NewSignerFromKey(k)
		if handle != "" {
			if _, err := st.Claim(ctx, handle, gossh.FingerprintSHA256(s.PublicKey()), "k"); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	stdin := "" // what the player types after the command
	run := func(s gossh.Signer, cmd string) string {
		t.Helper()
		var c *gossh.Client
		var err error
		for range 50 {
			c, err = gossh.Dial("tcp", addr, &gossh.ClientConfig{
				User: "t", Auth: []gossh.AuthMethod{gossh.PublicKeys(s)},
				HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec // test server
			})
			if err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		sess, err := c.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		sess.Stdin = strings.NewReader(stdin)
		out, _ := sess.CombinedOutput(cmd)
		return string(out)
	}

	admin, alice, bob, guest := key("ada"), key("alice"), key("bob"), key("")
	adaID, _ := st.AccountID(ctx, "ada")
	st.MakeAdmin(adaID)

	if out := run(alice, "admin conns"); !strings.Contains(out, `unknown command "admin"`) {
		t.Fatalf("non-admin saw: %q", out)
	}
	if out := run(guest, "report bob rude"); !strings.Contains(out, "create an account first") {
		t.Fatalf("guest report: %q", out)
	}
	if out := run(alice, "report nobody rude"); !strings.Contains(out, "no captain") {
		t.Fatalf("unknown target: %q", out)
	}
	if out := run(alice, "report BOB called me \x1b]0;names\x07"); !strings.Contains(out, "reported") {
		t.Fatalf("report: %q", out)
	}
	out := run(admin, "admin reports")
	if !strings.Contains(out, "#1") || !strings.Contains(out, "alice → bob: called me") || strings.Contains(out, "\x1b") {
		t.Fatalf("reports: %q", out)
	}
	if out := run(admin, "admin resolve 1"); !strings.Contains(out, "resolved 1") {
		t.Fatalf("resolve: %q", out)
	}
	if out := run(admin, "admin reports"); !strings.Contains(out, "no open reports") {
		t.Fatalf("after resolve: %q", out)
	}
	if out := run(admin, "admin conns"); !strings.Contains(out, "connected") {
		t.Fatalf("conns: %q", out)
	}
	if out := run(admin, "admin rename alice alicia"); !strings.Contains(out, "renamed alice to alicia") {
		t.Fatalf("rename: %q", out)
	}
	if out := run(admin, "admin ban bob"); !strings.Contains(out, "banned bob") {
		t.Fatalf("ban: %q", out)
	}
	if _, _, ok, _ := st.AccountByKey(ctx, gossh.FingerprintSHA256(bob.PublicKey())); ok {
		t.Fatal("a banned key still signs in")
	}
	if out := run(bob, "report alicia revenge"); !strings.Contains(out, "create an account first") {
		t.Fatalf("banned captain reported: %q", out)
	}
	if out := run(admin, "admin unban bob"); !strings.Contains(out, "unbanned bob") {
		t.Fatalf("unban: %q", out)
	}
	if _, _, ok, _ := st.AccountByKey(ctx, gossh.FingerprintSHA256(bob.PublicKey())); !ok {
		t.Fatal("unbanned key does not sign in")
	}

	// `login CODE` signs a browser in only after the player types yes, so a
	// code someone else sent cannot take the account over unasked.
	hash := []byte("browser-session-hash")
	if err := st.CreateLinkCode(ctx, store.LinkCode{Code: "ABC-DEF", Direction: store.WebToSSH, SessionHash: hash, Expires: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if out := run(admin, "login ABC-DEF"); !strings.Contains(out, "full access") || !strings.Contains(out, "cancelled") {
		t.Fatalf("login without yes: %q", out)
	}
	if _, _, ok, _ := st.SessionAccount(ctx, hash); ok {
		t.Fatal("login signed in without a yes")
	}
	stdin = "yes\n"
	if out := run(admin, "login ABC-DEF"); !strings.Contains(out, "Signed in as ada") {
		t.Fatalf("login with yes: %q", out)
	}
	if _, handle, ok, _ := st.SessionAccount(ctx, hash); !ok || handle != "ada" {
		t.Fatal("login with yes did not sign in")
	}
}
