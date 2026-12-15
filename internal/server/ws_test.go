package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// A browser connects, gets a guest identity that survives a reconnect, and
// can start a game.
func TestWebSocketGuestPlays(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	h := hub.New(hub.Options{Clock: clock.Real{}, Store: store.NewMemory(), Logger: log})
	srv := httptest.NewServer(New(Config{Static: fstest.MapFS{}, Logger: log, Hub: h}).Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"

	dial := func(cookie string) (*websocket.Conn, string) {
		hdr := http.Header{}
		if cookie != "" {
			hdr.Set("Cookie", cookie)
		}
		c, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatal(err)
		}
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		set := ""
		for _, ck := range resp.Cookies() {
			if ck.Name == guestCookie {
				set = ck.Name + "=" + ck.Value
			}
		}
		return c, set
	}
	recv := func(c *websocket.Conn, want string) proto.Message {
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				t.Fatalf("waiting for %s: %v", want, err)
			}
			var env proto.Envelope
			if err := json.Unmarshal(b, &env); err != nil {
				t.Fatal(err)
			}
			if env.T == want {
				m, err := proto.Decode(env)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
		}
	}

	c, cookie := dial("")
	if cookie == "" {
		t.Fatal("no guest cookie set")
	}
	first := recv(c, "hello").(proto.Hello).You
	if !first.Guest {
		t.Fatalf("identity %+v", first)
	}
	b, _ := json.Marshal(proto.Encode(0, proto.BotPlay{Mode: "classic", TC: "2+1", Bot: "dinghy"}))
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	snap := recv(c, "match.snapshot").(proto.MatchSnapshot)
	_ = c.Close(websocket.StatusNormalClosure, "")

	// Same cookie: same player, straight back into the match.
	c2, _ := dial(cookie)
	defer func() { _ = c2.Close(websocket.StatusNormalClosure, "") }()
	if again := recv(c2, "hello").(proto.Hello).You; again.ID != first.ID {
		t.Fatalf("reconnect is a different player: %s vs %s", again.ID, first.ID)
	}
	if back := recv(c2, "match.snapshot").(proto.MatchSnapshot); back.Match != snap.Match {
		t.Fatalf("reconnected into %s, want %s", back.Match, snap.Match)
	}

	// Garbage is answered, not fatal.
	_ = c2.Write(ctx, websocket.MessageText, []byte("nope"))
	recv(c2, "error")
}
