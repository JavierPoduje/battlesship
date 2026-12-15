package clock

import "time"

// TimeControl is a base time plus an increment added after each move.
type TimeControl struct {
	ID        string
	Base      time.Duration
	Increment time.Duration
}

// The time controls (plan §4.1). Placement time is separate.
var (
	Blitz = TimeControl{ID: "2+1", Base: 2 * time.Minute, Increment: time.Second}
	Rapid = TimeControl{ID: "5+3", Base: 5 * time.Minute, Increment: 3 * time.Second}
)

// Bank is a two-player chess clock. Only the player to move loses time.
// It holds no timers: the caller asks FlagIn how long until the running
// player's flag falls and schedules that itself. Not safe for concurrent use
// (the match actor owns it).
type Bank struct {
	left    [2]time.Duration
	inc     time.Duration
	running int // -1 when stopped
	since   time.Time
}

// NewBank gives both players the full base time, stopped.
func NewBank(tc TimeControl) *Bank {
	return &Bank{left: [2]time.Duration{tc.Base, tc.Base}, inc: tc.Increment, running: -1}
}

// Start runs player p's clock from now. If another player's clock was
// running it is stopped first, without increment.
func (b *Bank) Start(p int, now time.Time) {
	b.Stop(now)
	b.running, b.since = p, now
}

// Stop freezes the running clock (end of game, server downtime).
func (b *Bank) Stop(now time.Time) {
	if b.running >= 0 {
		b.left[b.running] -= now.Sub(b.since)
		b.running = -1
	}
}

// Running is the player whose clock runs, or -1.
func (b *Bank) Running() int { return b.running }

// Moved ends the running player's turn: if their time ran out first they
// have flagged (no increment, and nobody's clock runs); otherwise they get
// the increment and the opponent's clock starts.
func (b *Bank) Moved(now time.Time) (flagged bool) {
	p := b.running
	if p < 0 {
		return false
	}
	b.Stop(now)
	if b.left[p] <= 0 {
		b.left[p] = 0
		return true
	}
	b.left[p] += b.inc
	b.Start(1-p, now)
	return false
}

// Left is player p's remaining time at now, never negative.
func (b *Bank) Left(p int, now time.Time) time.Duration {
	d := b.left[p]
	if p == b.running {
		d -= now.Sub(b.since)
	}
	return max(d, 0)
}

// FlagIn is how long until the running player's flag falls (0 if it
// already has), or ok=false when no clock runs.
func (b *Bank) FlagIn(now time.Time) (d time.Duration, ok bool) {
	if b.running < 0 {
		return 0, false
	}
	return b.Left(b.running, now), true
}
