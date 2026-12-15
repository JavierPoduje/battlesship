package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
