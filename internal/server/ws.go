package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

const (
	guestCookie = "bs_guest"
	wsDepth     = 256              // server messages that may wait for a slow browser
	wsMaxFrame  = 16 << 10         // client messages are small; anything bigger is abuse
	wsIdle      = 75 * time.Second // the client pings every 25s
)

var guestRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// webGuest is the browser's guest identity: a random id in an HttpOnly
// cookie, so a reload or a dropped connection comes back as the same player.
// shortcut: guests only until Phase 5 adds accounts to the web.
func webGuest(w http.ResponseWriter, r *http.Request) proto.Identity {
	token := ""
	if c, err := r.Cookie(guestCookie); err == nil && guestRe.MatchString(c.Value) {
		token = c.Value
	} else {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		token = hex.EncodeToString(b)
		http.SetCookie(w, &http.Cookie{
			Name: guestCookie, Value: token, Path: "/", MaxAge: 365 * 24 * 3600,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		})
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(token))
	n := h.Sum64()
	// The id is stored with every game, so it is a hash: the cookie itself
	// never leaves the browser and this check.
	sum := sha256.Sum256([]byte(token))
	return proto.Identity{ID: "guest:web:" + hex.EncodeToString(sum[:16]), Label: fmt.Sprintf("guest-%04d", n%10000), Guest: true}
}

// kickGrace lets a kicked client read why before its connection closes.
const kickGrace = 2 * time.Second

// wsConn is the hub's view of one browser. Send never blocks the match: a
// browser that falls wsDepth messages behind is closed and resumes on
// reconnect.
type wsConn struct {
	ch     chan proto.Envelope
	once   sync.Once
	cancel context.CancelFunc
}

func (c *wsConn) Send(e proto.Envelope) {
	select {
	case c.ch <- e:
	default:
		c.once.Do(c.cancel)
	}
}

// Close ends the connection shortly, after the reason has been written.
func (c *wsConn) Close() { time.AfterFunc(kickGrace, func() { c.once.Do(c.cancel) }) }

func wsHandler(h *hub.Hub, identify func(http.ResponseWriter, *http.Request) proto.Identity) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := identify(w, r)
		// The server's read/write timeouts would cut a long game short; the
		// read loop below has its own idle limit.
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
		conn, err := websocket.Accept(w, r, nil) // same-origin only by default
		if err != nil {
			return
		}
		conn.SetReadLimit(wsMaxFrame)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		c := &wsConn{ch: make(chan proto.Envelope, wsDepth), cancel: cancel}
		sess := h.Connect(id, "web", c)
		defer h.Disconnect(sess)

		go func() { // writer: the only goroutine that writes to the socket
			defer cancel()
			for {
				select {
				case e := <-c.ch:
					b, _ := json.Marshal(e)
					wctx, done := context.WithTimeout(ctx, 10*time.Second)
					err := conn.Write(wctx, websocket.MessageText, b)
					done()
					if err != nil {
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}()

		for {
			rctx, done := context.WithTimeout(ctx, wsIdle)
			_, b, err := conn.Read(rctx)
			done()
			if err != nil {
				break
			}
			var env proto.Envelope
			if json.Unmarshal(b, &env) != nil {
				c.Send(proto.Encode(0, proto.Error{Code: "bad_message", Message: "not a protocol envelope"}))
				continue
			}
			h.Handle(sess, env)
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
}
