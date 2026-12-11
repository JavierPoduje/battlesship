package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func newTestServer(static fstest.MapFS) http.Handler {
	return New(Config{Version: "test", Static: static, Logger: nil}).Handler()
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestSPA(t *testing.T) {
	h := newTestServer(fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html>app")},
		"assets/app-abc.js": {Data: []byte("console.log(1)")},
		"favicon.svg":       {Data: []byte("<svg/>")},
	})

	cases := []struct {
		path, wantBody, wantCache string
		wantStatus                int
	}{
		{"/", "app", "no-cache", 200},
		{"/leaderboard", "app", "no-cache", 200},
		{"/p/kestrel", "app", "no-cache", 200},
		{"/assets/app-abc.js", "console.log", "public, max-age=31536000, immutable", 200},
		{"/favicon.svg", "<svg", "public, max-age=3600", 200},
		{"/assets/missing.js", "404", "", 404},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			r := get(t, h, tc.path)
			if r.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", r.Code, tc.wantStatus)
			}
			if got := r.Header().Get("Cache-Control"); got != tc.wantCache {
				t.Errorf("Cache-Control %q, want %q", got, tc.wantCache)
			}
			if b := r.Body.String(); !strings.Contains(b, tc.wantBody) {
				t.Errorf("body %q does not contain %q", b, tc.wantBody)
			}
		})
	}
}

func TestUnbuiltClientExplainsItself(t *testing.T) {
	r := get(t, newTestServer(fstest.MapFS{}), "/")
	if r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "make web") {
		t.Fatalf("got %d, want 503 pointing at `make web`", r.Code)
	}
}

func TestHealthz(t *testing.T) {
	r := get(t, newTestServer(fstest.MapFS{}), "/healthz")
	if r.Code != http.StatusOK || r.Body.String() != "ok test\n" {
		t.Fatalf("unexpected healthz response")
	}
}

func TestSecurityHeaders(t *testing.T) {
	r := get(t, newTestServer(fstest.MapFS{"index.html": {Data: []byte("x")}}), "/")
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "Cross-Origin-Opener-Policy"} {
		if r.Header().Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if csp := r.Header().Get("Content-Security-Policy"); strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP must not allow inline script or style: %s", csp)
	}
}
