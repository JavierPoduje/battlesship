package sshserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/bot"
	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// finishes reports every finished match.
type finishes struct {
	*store.Memory
	done chan match.Event
}

func (f finishes) Finish(ctx context.Context, st *match.State, e match.Event) (match.End, error) {
	d, err := f.Memory.Finish(ctx, st, e)
	f.done <- e
	return d, err
}

type screen struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *screen) has(sub string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Contains(s.buf.Bytes(), []byte(sub))
}

// A guest connects over real SSH, picks a bot from the menu, auto-places
// and fires at every cell until the game ends; the result is stored.
func TestGuestPlaysABotOverSSH(t *testing.T) {
	old := bot.Think
	bot.Think = [2]time.Duration{time.Millisecond, 2 * time.Millisecond}
	t.Cleanup(func() { bot.Think = old })

	st := finishes{store.NewMemory(), make(chan match.Event, 1)}
	log := slog.New(slog.DiscardHandler)
	h := hub.New(hub.Options{Clock: clock.Real{}, Store: st, Logger: log})
	_, hostKey, _ := ed25519.GenerateKey(rand.Reader)
	pemBlock, err := gossh.MarshalPrivateKey(hostKey, "")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	srv, err := New(Config{Addr: addr, HostKeyPEM: pem.EncodeToMemory(pemBlock), Version: "test", Logger: log, Hub: h, Accounts: st, Stats: st, PublicURL: "https://x"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ListenAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	_, clientKey, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := gossh.NewSignerFromKey(clientKey)
	var client *gossh.Client
	for range 50 { // the listener starts asynchronously
		client, err = gossh.Dial("tcp", addr, &gossh.ClientConfig{
			User: "test", Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)},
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
	defer func() { _ = client.Close() }()
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	if err := sess.RequestPty("xterm-256color", 30, 100, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	out := &screen{}
	sess.Stdout = out
	in, _ := sess.StdinPipe()
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, out, "Quick play")
	press := func(keys ...string) {
		for _, k := range keys {
			_, _ = io.WriteString(in, k)
			time.Sleep(15 * time.Millisecond)
		}
	}
	const (
		up    = "\x1b[A"
		down  = "\x1b[B"
		right = "\x1b[C"
		left  = "\x1b[D"
		enter = "\r"
	)
	// Wait for each move to show before the next key: under -race a key
	// can otherwise land before the menu is ready for it.
	press(down)
	waitFor(t, out, "▸ Ranked")
	press(down)
	waitFor(t, out, "▸ Play a bot")
	press(enter) // the bot list, Kraken selected
	waitFor(t, out, "Dinghy")
	press(up, up)
	waitFor(t, out, "▸ Dinghy")
	press(enter)
	waitFor(t, out, "Your fleet")
	press("a")
	waitFor(t, out, "Enemy waters")
	for range 9 { // aim starts mid-board: go to A1
		press(up, left)
	}

	// Serpentine over the board, down then up, until the game ends. Each cell
	// gets a few enters; one that lands on their turn is ignored and the
	// cell is caught on a later pass, so a slow bot (CI, -race) is fine.
	var end match.Event
	timeout := time.After(60 * time.Second)
	rows := 0
sweep:
	for pass := 0; ; pass++ {
		for row := range 10 {
			for i := range 10 {
				for range 4 {
					select {
					case end = <-st.done:
						break sweep
					case <-timeout:
						t.Fatal("game did not end")
					default:
					}
					press(enter)
				}
				if i < 9 {
					if rows%2 == 0 {
						press(right)
					} else {
						press(left)
					}
				}
			}
			rows++
			if row < 9 {
				if pass%2 == 0 {
					press(down)
				} else {
					press(up)
				}
			}
		}
	}
	if end.End.Reason != "sunk" {
		t.Fatalf("game ended by %q, want every ship sunk", end.End.Reason)
	}
	waitFor(t, out, "replay:")

	// The record commands answer plain text, JSON and errors.
	if _, err := st.CreateAccount(context.Background(), "kestrel"); err != nil {
		t.Fatal(err)
	}
	run := func(cmd string) (string, error) {
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		b, err := s.CombinedOutput(cmd)
		return string(b), err
	}
	if o, err := run("top salvo"); err != nil || !strings.Contains(o, "Leaderboard · Salvo") {
		t.Fatalf("top: %v %q", err, o)
	}
	o, err := run("stats KESTREL --json")
	var p proto.Profile
	if err != nil || json.Unmarshal([]byte(o), &p) != nil || p.Handle != "kestrel" {
		t.Fatalf("stats --json: %v %q", err, o)
	}
	for _, bad := range []string{"top chess", "stats nobody", "stats"} {
		if o, err := run(bad); err == nil || strings.Contains(o, "\x1b") {
			t.Fatalf("%s: want an error, got %q", bad, o)
		}
	}
}

func waitFor(t *testing.T, s *screen, sub string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s.has(sub) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Fatalf("never saw %q on screen; last output:\n%s", sub, tail(s.buf.String(), 2000))
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
