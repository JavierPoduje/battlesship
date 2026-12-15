package clock

import (
	"fmt"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func TestFakeAdvance(t *testing.T) {
	c := NewFake(t0)
	var got []string
	c.AfterFunc(2*time.Second, func() { got = append(got, "b@"+c.Now().Sub(t0).String()) })
	c.AfterFunc(time.Second, func() {
		got = append(got, "a@"+c.Now().Sub(t0).String())
		c.AfterFunc(500*time.Millisecond, func() { got = append(got, "nested@"+c.Now().Sub(t0).String()) })
	})
	stopped := c.AfterFunc(1500*time.Millisecond, func() { got = append(got, "stopped") })
	late := c.AfterFunc(10*time.Second, func() { got = append(got, "late") })
	if !stopped.Stop() || stopped.Stop() {
		t.Fatal("Stop should succeed once")
	}
	c.Advance(2 * time.Second)
	want := "[a@1s nested@1.5s b@2s]"
	if s := fmt.Sprint(got); s != want {
		t.Fatalf("fired %s, want %s", s, want)
	}
	if c.Now() != t0.Add(2*time.Second) {
		t.Fatalf("now = %v", c.Now())
	}
	c.Advance(8 * time.Second)
	if late.Stop() {
		t.Fatal("Stop after firing should report false")
	}
}

func TestBankIncrementAndSwitch(t *testing.T) {
	b := NewBank(Blitz)
	b.Start(0, t0)
	now := t0.Add(10 * time.Second)
	if b.Moved(now) {
		t.Fatal("flagged with time left")
	}
	if got := b.Left(0, now); got != 2*time.Minute-10*time.Second+time.Second {
		t.Fatalf("player 0 left %v", got)
	}
	if b.Running() != 1 {
		t.Fatalf("running %d, want 1", b.Running())
	}
	later := now.Add(30 * time.Second)
	if got := b.Left(1, later); got != 90*time.Second {
		t.Fatalf("player 1 left %v", got)
	}
	if got := b.Left(0, later); got != 111*time.Second {
		t.Fatal("the waiting player's clock moved")
	}
}

// Flag fall at the boundaries: a move with time to spare is fine, a move at
// exactly zero or later is a flag, and FlagIn points at the exact instant.
func TestBankFlagBoundaries(t *testing.T) {
	tc := TimeControl{Base: 5 * time.Second, Increment: time.Second}
	for _, c := range []struct {
		after   time.Duration
		flagged bool
	}{
		{5*time.Second - time.Nanosecond, false},
		{5 * time.Second, true},
		{6 * time.Second, true},
	} {
		b := NewBank(tc)
		b.Start(0, t0)
		if d, ok := b.FlagIn(t0); !ok || d != 5*time.Second {
			t.Fatalf("FlagIn = %v %v", d, ok)
		}
		now := t0.Add(c.after)
		if got := b.Moved(now); got != c.flagged {
			t.Errorf("move after %v: flagged=%v, want %v", c.after, got, c.flagged)
		}
		if c.flagged && (b.Running() != -1 || b.Left(0, now) != 0) {
			t.Errorf("after a flag: running %d, left %v", b.Running(), b.Left(0, now))
		}
	}
}

// Downtime: Stop then Start credits the time the server was down.
func TestBankFreeze(t *testing.T) {
	b := NewBank(Rapid)
	b.Start(1, t0)
	b.Stop(t0.Add(time.Minute))
	if _, ok := b.FlagIn(t0); ok {
		t.Fatal("FlagIn while stopped")
	}
	b.Start(1, t0.Add(time.Hour))
	if got := b.Left(1, t0.Add(time.Hour)); got != 4*time.Minute {
		t.Fatalf("left after downtime %v, want 4m", got)
	}
}
