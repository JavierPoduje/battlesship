// Command swarm load-tests a running server with real clients: browsers
// over WebSocket that queue, get paired and play whole games with the
// Sonar bot's logic, and terminals over SSH that sit in the menu. It prints
// the move latency (fire sent → volley received), games played and, given
// the server's pid, its memory and CPU.
//
//	go run ./cmd/swarm -ws 2000 -ssh 500 -pid $(pgrep battlesship)
//
// Every client comes from one machine, so start the server with
// PER_IP_LIMITS=off.
package main

import (
	"context"
	"crypto/ed25519"
	cryptorand "crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/bot"
	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

type stats struct {
	mu        sync.Mutex
	lat       []time.Duration
	ws, ssh   atomic.Int64
	games     atomic.Int64
	failures  atomic.Int64
	limited   atomic.Int64
	lastError atomic.Value
}

func (s *stats) observe(d time.Duration) {
	s.mu.Lock()
	s.lat = append(s.lat, d)
	s.mu.Unlock()
}

// take returns and clears the latencies seen since the last call.
func (s *stats) take() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.lat
	s.lat = nil
	return out
}

func (s *stats) fail(err error) {
	s.failures.Add(1)
	s.lastError.Store(err.Error())
}

func pct(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	return ds[min(len(ds)-1, int(float64(len(ds))*p))]
}

func main() {
	httpURL := flag.String("http", "http://127.0.0.1:8080", "the server's web address")
	sshAddr := flag.String("ssh", "127.0.0.1:2222", "the server's SSH address")
	nWS := flag.Int("ws", 100, "browser clients that play")
	nSSH := flag.Int("ssh-n", 0, "terminal clients that idle in the menu")
	ramp := flag.Duration("ramp", 30*time.Second, "time to connect everyone")
	hold := flag.Duration("hold", 60*time.Second, "time to keep playing once everyone is in")
	pid := flag.Int("pid", 0, "the server's pid, to sample its memory and CPU")
	flag.Parse()
	bot.Think = [2]time.Duration{300 * time.Millisecond, 900 * time.Millisecond}

	st := &stats{}
	ctx, cancel := context.WithTimeout(context.Background(), *ramp+*hold)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(*httpURL, "http") + "/ws"

	var wg sync.WaitGroup
	total := *nWS + *nSSH
	gap := *ramp / time.Duration(max(total, 1))
	go func() {
		for i := range total {
			if ctx.Err() != nil {
				return
			}
			if i < *nWS {
				wg.Go(func() { player(ctx, wsURL, i, st) })
			} else {
				wg.Go(func() { terminal(ctx, *sshAddr, st) })
			}
			time.Sleep(gap)
		}
	}()

	fmt.Printf("swarm: %d web players + %d terminals over %s, then %s\n", *nWS, *nSSH, *ramp, *hold)
	fmt.Println("   time      ws     ssh   games  moves     p50     p99  failures  server")
	start := time.Now()
	var all []time.Duration
	var peakWS, peakSSH int64
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	report := func() {
		ds := st.take()
		all = append(all, ds...)
		peakWS, peakSSH = max(peakWS, st.ws.Load()), max(peakSSH, st.ssh.Load())
		slices.Sort(ds)
		fmt.Printf("%7s %7d %7d %7d %6d %7s %7s %9d  %s\n", time.Since(start).Round(time.Second),
			st.ws.Load(), st.ssh.Load(), st.games.Load(), len(ds),
			pct(ds, .5).Round(time.Millisecond), pct(ds, .99).Round(time.Millisecond), st.failures.Load(), sample(*pid))
	}
	for done := false; !done; {
		select {
		case <-ctx.Done():
			done = true
		case <-tick.C:
			report()
		}
	}
	report()
	slices.Sort(all)
	fmt.Printf("\ntotal: %d moves, p50 %s, p99 %s, max %s; %d games; peak %d ws + %d ssh; %d failures, %d rate-limited\n",
		len(all), pct(all, .5).Round(time.Millisecond), pct(all, .99).Round(time.Millisecond),
		pct(all, 1).Round(time.Millisecond), st.games.Load(), peakWS, peakSSH, st.failures.Load(), st.limited.Load())
	if e, ok := st.lastError.Load().(string); ok {
		fmt.Println("last failure:", e)
	}
	cancel()
	wg.Wait()
}

// sample reads the server's resident memory and CPU share from ps.
func sample(pid int) string {
	if pid == 0 {
		return ""
	}
	out, err := exec.Command("ps", "-o", "rss=,%cpu=", "-p", fmt.Sprint(pid)).Output()
	if err != nil {
		return "?"
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return "?"
	}
	var kb int
	_, _ = fmt.Sscan(f[0], &kb)
	return fmt.Sprintf("%d MB, %s%% cpu", kb/1024, f[1])
}

// player is one browser: it queues for quick play, plays each game with
// Sonar's logic and queues again, until ctx ends.
func player(ctx context.Context, url string, n int, st *stats) {
	c, res, err := websocket.Dial(ctx, url, nil)
	if res != nil && res.Body != nil {
		_ = res.Body.Close()
	}
	if err != nil {
		if ctx.Err() == nil {
			st.fail(err)
		}
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(1 << 20)
	st.ws.Add(1)
	defer st.ws.Add(-1)

	var mu sync.Mutex
	var fired time.Time
	send := func(m proto.Message) {
		if _, ok := m.(proto.Fire); ok {
			mu.Lock()
			fired = time.Now()
			mu.Unlock()
		}
		b, _ := json.Marshal(proto.Encode(0, m))
		_ = c.Write(ctx, websocket.MessageText, b)
	}
	queue := func() { send(proto.QueueJoin{Mode: "classic", TC: clock.Rapid.ID}) }
	b := bot.NewClient(bot.Sonar{}, clock.Real{}, rand.New(rand.NewPCG(uint64(n), 7)), send)
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				st.fail(err)
			}
			return
		}
		var env proto.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch env.T {
		case "hello":
			queue()
		case "error":
			if m, _ := proto.Decode(env); m.(proto.Error).Code == "rate_limited" {
				st.limited.Add(1)
			}
		case "match.event":
			m, err := proto.Decode(env)
			if err != nil {
				continue
			}
			switch m.(proto.MatchEvent).Kind {
			case "volley":
				mu.Lock()
				if !fired.IsZero() {
					st.observe(time.Since(fired))
					fired = time.Time{}
				}
				mu.Unlock()
			case "finished":
				st.games.Add(1)
				b.Send(env)
				queue()
				continue
			}
		}
		b.Send(env)
	}
}

// terminal is one SSH player sitting in the menu: the server keeps a
// Bubble Tea program, its renders and its hub session alive for it.
func terminal(ctx context.Context, addr string, st *stats) {
	_, key, _ := ed25519.GenerateKey(cryptorand.Reader)
	signer, _ := gossh.NewSignerFromKey(key)
	c, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{
		User: "swarm", Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec // load test against our own server
		Timeout:         10 * time.Second,
	})
	if err != nil {
		st.fail(err)
		return
	}
	defer func() { _ = c.Close() }()
	sess, err := c.NewSession()
	if err != nil {
		st.fail(err)
		return
	}
	if err := sess.RequestPty("xterm-256color", 30, 100, gossh.TerminalModes{}); err != nil {
		st.fail(err)
		return
	}
	out, _ := sess.StdoutPipe()
	go func() { _, _ = io.Copy(io.Discard, out) }()
	if err := sess.Shell(); err != nil {
		st.fail(err)
		return
	}
	st.ssh.Add(1)
	defer st.ssh.Add(-1)
	<-ctx.Done()
	_ = sess.Close()
}
