// Command sshplay drives the terminal client the way a person would. By
// default it plays one game: it joins a room (or plays a bot), auto-places
// and fires at every cell until the game ends, then prints the outcome it
// saw on screen. The identity modes claim a callsign, run `login CODE`, or
// print the open-in-browser link. The e2e tests and production smoke tests
// use it.
//
//	go run ./cmd/sshplay -addr battlesship.com:22 -bot kraken
//	go run ./cmd/sshplay -addr 127.0.0.1:2222 -join XK4P
//	go run ./cmd/sshplay -key k1 -claim kestrel
//	go run ./cmd/sshplay -key k1 -login K7Q-2MX
//	go run ./cmd/sshplay -key k1 -open
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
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
	keyFile := flag.String("key", "", "private key file to use (created if missing); default: a fresh key")
	claim := flag.String("claim", "", "claim this callsign, then quit")
	login := flag.String("login", "", "run `login CODE` and print what the server says")
	open := flag.Bool("open", false, "print the open-in-browser link, then quit")
	flag.Parse()
	signer, err := loadKey(*keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sshplay:", err)
		os.Exit(1)
	}
	var outcome string
	switch {
	case *claim != "":
		outcome, err = tui(*addr, signer, func(out *screen, press func(...string)) (string, error) {
			press("c")
			press(strings.Split(*claim, "")...)
			press(enter)
			return "claimed", out.wait("Welcome aboard", 10*time.Second)
		})
	case *open:
		outcome, err = tui(*addr, signer, func(out *screen, press func(...string)) (string, error) {
			press("w")
			if err := out.wait("/link/", 10*time.Second); err != nil {
				return "", err
			}
			m := linkRe.FindString(ansi.Strip(out.String()))
			if m == "" {
				return "", errors.New("no link on screen")
			}
			return m, nil
		})
	case *login != "":
		outcome, err = command(*addr, signer, "login "+*login)
	default:
		outcome, err = play(*addr, signer, *join, *botName, *timeout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sshplay:", err)
		os.Exit(1)
	}
	fmt.Println(outcome)
}

var linkRe = regexp.MustCompile(`https?://\S+/link/[A-Z0-9]{3}-[A-Z0-9]{3}`)

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// loadKey reads an OpenSSH private key, creating it first if needed. With
// no file, every run is a new (guest) key.
func loadKey(file string) (gossh.Signer, error) {
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			return gossh.ParsePrivateKey(b)
		}
	}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	if file != "" {
		block, err := gossh.MarshalPrivateKey(key, "")
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
			return nil, err
		}
	}
	return gossh.NewSignerFromKey(key)
}

func dial(addr string, signer gossh.Signer) (*gossh.Client, error) {
	return gossh.Dial("tcp", addr, &gossh.ClientConfig{
		User: "sshplay", Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec // a test client: the host key is not what is tested
		Timeout:         10 * time.Second,
	})
}

// command runs a non-interactive command and returns its output.
func command(addr string, signer gossh.Signer, cmd string) (string, error) {
	client, err := dial(addr, signer)
	if err != nil {
		return "", err
	}
	defer func() { _ = client.Close() }()
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer func() { _ = sess.Close() }()
	sess.Stdin = strings.NewReader("yes\n") // login asks before it acts
	out, err := sess.CombinedOutput(cmd)
	if err != nil && len(out) > 0 { // the server's message says more than the exit status
		err = errors.New(strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), err
}

// tui opens the terminal client, waits for the menu, and runs do.
func tui(addr string, signer gossh.Signer, do func(out *screen, press func(...string)) (string, error)) (string, error) {
	client, err := dial(addr, signer)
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
	if err := sess.Shell(); err != nil {
		return "", err
	}
	if err := out.wait("Quick play", 10*time.Second); err != nil {
		return "", err
	}
	res, err := do(out, func(keys ...string) {
		for _, k := range keys {
			_, _ = io.WriteString(in, k)
			time.Sleep(25 * time.Millisecond)
		}
	})
	if err != nil { // show what the screen said
		screen := ansi.Strip(out.String())
		err = fmt.Errorf("%w; screen ends with:\n%s", err, screen[max(0, len(screen)-600):])
	}
	return res, err
}

func play(addr string, signer gossh.Signer, join, botName string, timeout time.Duration) (string, error) {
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
	if err := out.wait("Your fleet", 15*time.Second); err != nil {
		return "", err
	}
	press("a")
	if err := out.wait("Enemy waters", time.Minute); err != nil {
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
	for _, o := range []string{"Victory", "Defeat"} {
		if out.has(o) {
			return strings.ToLower(o), nil
		}
	}
	return "over", nil
}
