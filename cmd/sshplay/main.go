// Command sshplay plays one game over SSH the way a person would: it opens
// the terminal client, joins a room (or plays a bot), auto-places and fires
// at every cell until the game ends, then prints the outcome it saw on
// screen. The cross-client e2e test and production smoke tests use it.
//
//	go run ./cmd/sshplay -addr battlesship.com:22 -bot kraken
//	go run ./cmd/sshplay -addr 127.0.0.1:2222 -join XK4P
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

const (
	up    = "\x1b[A"
	down  = "\x1b[B"
	right = "\x1b[C"
	left  = "\x1b[D"
	enter = "\r"
)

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

func (s *screen) wait(sub string, d time.Duration) error {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s.has(sub) {
			return nil
		}
	}
	return fmt.Errorf("never saw %q", sub)
}

func main() {
	addr := flag.String("addr", "127.0.0.1:2222", "SSH address")
	join := flag.String("join", "", "room code to join")
	botName := flag.String("bot", "dinghy", "bot to play when not joining: dinghy, sonar or kraken")
	timeout := flag.Duration("timeout", 5*time.Minute, "give up after")
	flag.Parse()
	outcome, err := play(*addr, *join, *botName, *timeout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sshplay:", err)
		os.Exit(1)
	}
	fmt.Println(outcome)
}

func play(addr, join, botName string, timeout time.Duration) (string, error) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		return "", err
	}
	client, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{
		User: "sshplay", Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec // a test client: the host key is not what is tested
		Timeout:         10 * time.Second,
	})
	if err != nil {
		return "", err
	}
	defer func() { _ = client.Close() }()
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer func() { _ = sess.Close() }()
	if err := sess.RequestPty("xterm-256color", 30, 100, gossh.TerminalModes{}); err != nil {
		return "", err
	}
	out := &screen{}
	sess.Stdout = out
	in, err := sess.StdinPipe()
	if err != nil {
		return "", err
	}
	if join != "" {
		err = sess.Start("join " + join)
	} else {
		err = sess.Shell()
	}
	if err != nil {
		return "", err
	}
	press := func(keys ...string) {
		for _, k := range keys {
			_, _ = io.WriteString(in, k)
			time.Sleep(25 * time.Millisecond)
		}
	}

	if join == "" {
		if err := out.wait("Quick play", 10*time.Second); err != nil {
			return "", err
		}
		press(down, down, enter) // the bot list opens on Kraken
		if err := out.wait("Dinghy", 5*time.Second); err != nil {
			return "", err
		}
		press(up, up)
		for _, b := range []string{"dinghy", "sonar", "kraken"} {
			if b == botName {
				press(enter)
				break
			}
			press(down)
		}
	}
	if err := out.wait("YOUR FLEET", 15*time.Second); err != nil {
		return "", err
	}
	press("a")
	if err := out.wait("ENEMY WATERS", time.Minute); err != nil {
		return "", err
	}

	// Sweep the board until the game ends. Enter on a cell already shot, or
	// out of turn, does nothing, so repeated sweeps are harmless.
	deadline := time.Now().Add(timeout)
	for !out.has("replay:") {
		for range 9 {
			press(up, left)
		}
		for row := 0; row < 10 && !out.has("replay:"); row++ {
			for i := 0; i < 10 && !out.has("replay:"); i++ {
				if time.Now().After(deadline) {
					return "", errors.New("the game did not end in time")
				}
				for range 4 {
					press(enter)
				}
				if i < 9 {
					press(map[bool]string{true: right, false: left}[row%2 == 0])
				}
			}
			press(down)
		}
	}
	time.Sleep(200 * time.Millisecond)
	for _, o := range []string{"VICTORY", "DEFEAT"} {
		if out.has(o) {
			return strings.ToLower(o), nil
		}
	}
	return "over", nil
}
