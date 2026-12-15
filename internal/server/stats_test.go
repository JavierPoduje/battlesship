package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

func TestStatsEndpoints(t *testing.T) {
	st := store.NewMemory()
	if _, err := st.CreateAccount(context.Background(), "kestrel"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{Static: fstest.MapFS{}, Logger: slog.New(slog.DiscardHandler), Stats: st}).Handler())
	defer srv.Close()
	c := newClient(t, srv.URL)

	var lb proto.Leaderboard
	if s := c.call("GET", "/api/v1/top/classic", nil, &lb); s != 200 || lb.Pool != "classic" || lb.Rows == nil {
		t.Fatalf("top: %d %+v", s, lb)
	}
	var p proto.Profile
	if s := c.call("GET", "/api/v1/players/KESTREL", nil, &p); s != 200 || p.Handle != "kestrel" || len(p.FirstShots) != 100 {
		t.Fatalf("profile: %d %+v", s, p)
	}
	for _, path := range []string{"/api/v1/top/chess", "/api/v1/players/nobody", "/api/v1/games/nope"} {
		if s := c.call("GET", path, nil, nil); s != http.StatusNotFound {
			t.Fatalf("%s: %d", path, s)
		}
	}
}

func TestLinkPreviews(t *testing.T) {
	st := store.NewMemory()
	if _, err := st.CreateAccount(context.Background(), "kestrel"); err != nil {
		t.Fatal(err)
	}
	static := fstest.MapFS{"index.html": {Data: []byte(`<head><meta property="og:title" content="battlesship" /></head>`)}}
	srv := httptest.NewServer(New(Config{Static: static, Logger: slog.New(slog.DiscardHandler), Stats: st, PublicURL: "https://example.test"}).Handler())
	defer srv.Close()
	get := func(path string) (int, string, string) {
		res, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, res.Header.Get("Content-Type"), string(b)
	}
	if s, ct, _ := get("/og/p/kestrel.png"); s != 200 || ct != "image/png" {
		t.Fatalf("profile card: %d %s", s, ct)
	}
	for _, path := range []string{"/og/p/nobody.png", "/og/g/nope.png", "/og/p/kestrel"} {
		if s, _, _ := get(path); s != http.StatusNotFound {
			t.Fatalf("%s: %d", path, s)
		}
	}
	_, _, body := get("/u/kestrel")
	if !strings.Contains(body, `og:image" content="https://example.test/og/p/kestrel.png"`) || !strings.Contains(body, "summary_large_image") {
		t.Fatalf("profile page meta: %s", body)
	}
	_, _, body = get("/u/%3Cb%3E")
	if strings.Contains(body, "<b>") {
		t.Fatalf("unescaped handle: %s", body)
	}
	if _, _, body = get("/play"); strings.Contains(body, "og:image") {
		t.Fatalf("meta on a page without a preview: %s", body)
	}
}
