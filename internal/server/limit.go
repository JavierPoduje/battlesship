package server

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Per-IP request limits on what costs the server something: the API, the
// game socket, link images and sign-in. Reads get a generous budget;
// anything that signs in, mints codes or writes gets a tight one. Pages and
// assets are cheap and cached, and are not limited, so people behind one
// shared address (an office, a phone carrier) are not starved.
var (
	looseRate = limit{rate.Limit(20), 100}
	tightRate = limit{rate.Every(2 * time.Second), 10}
)

type limit struct {
	r     rate.Limit
	burst int
}

// ipLimiter keeps one token bucket per client IP. Idle buckets are dropped
// once they are full again, so the map stays as small as the active set.
type ipLimiter struct {
	lim   limit
	mu    sync.Mutex
	ips   map[string]*rate.Limiter
	sweep time.Time
}

func newIPLimiter(l limit) *ipLimiter { return &ipLimiter{lim: l, ips: map[string]*rate.Limiter{}} }

func (l *ipLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.sweep) > time.Minute {
		for k, b := range l.ips {
			if b.TokensAt(now) >= float64(l.lim.burst) {
				delete(l.ips, k)
			}
		}
		l.sweep = now
	}
	b, ok := l.ips[ip]
	if !ok {
		b = rate.NewLimiter(l.lim.r, l.lim.burst)
		l.ips[ip] = b
	}
	return b.AllowN(now, 1)
}

// clientIP is the visitor's address. Fly's proxy sets Fly-Client-IP and
// clients cannot forge it there; elsewhere the socket address is used.
func clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("Fly-Client-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limited reports whether a request is counted at all.
func limited(r *http.Request) bool {
	p := r.URL.Path
	return p == "/ws" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/og/") || strings.HasPrefix(p, "/auth/")
}

// tight reports whether a request spends the strict budget.
func tight(r *http.Request) bool {
	return r.Method != http.MethodGet || strings.HasPrefix(r.URL.Path, "/auth/")
}

// rateLimit refuses a client over its budget with 429. off turns it into
// a pass-through (PER_IP_LIMITS=off, for tests from one machine).
func rateLimit(next http.Handler, off bool) http.Handler {
	if off {
		return next
	}
	loose, strict := newIPLimiter(looseRate), newIPLimiter(tightRate)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !limited(r) {
			next.ServeHTTP(w, r)
			return
		}
		ip, now := clientIP(r), time.Now()
		ok := loose.allow(ip, now)
		if ok && tight(r) {
			ok = strict.allow(ip, now)
		}
		if !ok {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}
