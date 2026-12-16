package hub

import (
	"sync/atomic"
	"testing"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

func countErrors(p *player, code string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.msgs {
		if e.T == "error" {
			if m, _ := proto.Decode(e); m.(proto.Error).Code == code {
				n++
			}
		}
	}
	return n
}

func TestMessageRateLimit(t *testing.T) {
	clk := clock.NewFake(t0)
	h := newHub(t, store.NewMemory(), clk)
	p := join(h, clk, proto.Identity{ID: "guest:a", Label: "a", Guest: true}, "web", false)
	for range MsgBurst + 20 {
		send(h, p, proto.Ping{})
	}
	// The burst passes; the rest (less what refilled meanwhile) is refused.
	if n := countErrors(p, "rate_limited"); n < 10 {
		t.Fatalf("%d refused", n)
	}
}

type closer struct {
	player
	closed atomic.Bool
}

func (c *closer) Close() { c.closed.Store(true) }

func TestKickAndShutdownNotice(t *testing.T) {
	clk := clock.NewFake(t0)
	h := newHub(t, store.NewMemory(), clk)
	c := &closer{}
	c.s = h.Connect(proto.Identity{ID: "acct-1", Label: "bob"}, "ssh", c)
	other := join(h, clk, proto.Identity{ID: "acct-2", Label: "ann"}, "web", false)

	if got := len(h.Conns()); got != 2 {
		t.Fatalf("%d conns", got)
	}
	if n := h.Kick("acct-1", "banned", "gone"); n != 1 || !c.closed.Load() || countErrors(&c.player, "banned") != 1 {
		t.Fatalf("kick: n=%d closed=%v", n, c.closed.Load())
	}
	if countErrors(other, "banned") != 0 {
		t.Fatal("kicked the wrong player")
	}
	h.Shutdown()
	if countErrors(other, "restarting") != 1 {
		t.Fatal("no restart notice")
	}
}
