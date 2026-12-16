package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/JavierPoduje/battlesship/internal/proto"
)

func TestRateLimit(t *testing.T) {
	h := newTestServer(fstest.MapFS{"index.html": {Data: []byte("app")}})
	do := func(method, path, ip string) int {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Fly-Client-IP", ip)
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	// Sign-in endpoints get the tight budget: a burst, then 429.
	codes := map[int]int{}
	for range tightRate.burst + 5 {
		codes[do(http.MethodGet, "/auth/github", "203.0.113.1")]++
	}
	if codes[http.StatusTooManyRequests] != 5 {
		t.Fatalf("tight budget: %v", codes)
	}
	// Another visitor is unaffected, and pages are still served to the first.
	if c := do(http.MethodGet, "/auth/github", "203.0.113.2"); c == http.StatusTooManyRequests {
		t.Fatal("limits leak across IPs")
	}
	if c := do(http.MethodGet, "/", "203.0.113.1"); c != http.StatusOK {
		t.Fatalf("page after tight limit: %d", c)
	}
	// Health checks, pages and assets are never limited.
	for range looseRate.burst + 10 {
		if c := do(http.MethodGet, "/healthz", "203.0.113.3"); c != http.StatusOK {
			t.Fatalf("healthz limited: %d", c)
		}
		if c := do(http.MethodGet, "/", "203.0.113.3"); c != http.StatusOK {
			t.Fatalf("page limited: %d", c)
		}
	}
	// The API is, on the loose budget.
	codes = map[int]int{}
	for range looseRate.burst + 5 {
		codes[do(http.MethodGet, "/api/v1/status", "203.0.113.4")]++
	}
	if codes[http.StatusTooManyRequests] < 4 {
		t.Fatalf("loose budget: %v", codes)
	}
}

func TestIPLimiterForgetsIdleVisitors(t *testing.T) {
	l := newIPLimiter(limit{1, 2})
	now := time.Now()
	l.allow("a", now)
	l.allow("b", now)
	l.allow("c", now.Add(2*time.Minute)) // a and b are full again: swept
	if len(l.ips) != 1 {
		t.Fatalf("%d buckets kept", len(l.ips))
	}
}

func TestStatus(t *testing.T) {
	rec := get(t, newTestServer(fstest.MapFS{}), "/api/v1/status")
	var st proto.Status
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if st.Version != "test" || !st.Database || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%+v", st)
	}
}
