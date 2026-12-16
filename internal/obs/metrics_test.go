package obs

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

type sink struct{}

func (sink) Send(proto.Envelope) {}

// The counters on /metrics are the ones players see.
func TestMetricsMatchPresence(t *testing.T) {
	h := hub.New(hub.Options{Clock: clock.NewFake(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)), Store: store.NewMemory(), Exhibition: true})
	h.Tick()
	h.Connect(proto.Identity{ID: "guest:a", Label: "a", Guest: true}, "ssh", sink{})
	h.Connect(proto.Identity{ID: "guest:b", Label: "b", Guest: true}, "web", sink{})
	h.Connect(proto.Identity{ID: "guest:c", Label: "c", Guest: true}, "web", sink{})
	srv := httptest.NewServer(Metrics(h))
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	body := string(b)
	p := h.Presence()
	for _, want := range []string{
		`battlesship_online{client="ssh"} 1`, `battlesship_online{client="web"} 2`,
		"battlesship_at_sea 0", "battlesship_queue 0", "go_goroutines",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q (presence %+v) in:\n%s", want, p, body)
		}
	}
}
