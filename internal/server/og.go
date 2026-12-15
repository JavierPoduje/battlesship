package server

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/og"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// Link previews: /og/g/{id}.png is a finished game's final position,
// /og/p/{handle}.png a captain's card. Pages under /g/ and /u/ carry their
// image in <meta>, so a pasted link unfurls into the board.

const (
	ogProfileTTL = 10 * time.Minute // profiles change; finished games do not
	ogCacheMax   = 512
)

type ogCache struct {
	mu sync.Mutex
	m  map[string]ogEntry
}

type ogEntry struct {
	png     []byte
	expires time.Time // zero: never
}

func (c *ogCache) get(key string, ttl time.Duration, render func() ([]byte, error)) ([]byte, error) {
	now := time.Now()
	c.mu.Lock()
	e, ok := c.m[key]
	c.mu.Unlock()
	if ok && (e.expires.IsZero() || now.Before(e.expires)) {
		return e.png, nil
	}
	b, err := render()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= ogCacheMax {
		c.m = map[string]ogEntry{} // shortcut: drop all when full, an LRU if previews get hot
	}
	e = ogEntry{png: b}
	if ttl > 0 {
		e.expires = now.Add(ttl)
	}
	c.m[key] = e
	return b, nil
}

func ogRoutes(mux *http.ServeMux, st Stats, log interface{ Error(string, ...any) }) {
	cache := &ogCache{m: map[string]ogEntry{}}
	serve := func(w http.ResponseWriter, b []byte, err error, maxAge string) {
		if err != nil {
			if !errors.Is(err, errNotShown) {
				log.Error("og", "err", err)
			}
			http.NotFound(w, nil)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age="+maxAge)
		_, _ = w.Write(b)
	}
	mux.HandleFunc("GET /og/g/{file}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutSuffix(r.PathValue("file"), ".png")
		if !ok {
			http.NotFound(w, r)
			return
		}
		b, err := cache.get("g/"+id, 0, func() ([]byte, error) {
			rep, err := st.Replay(r.Context(), id)
			if err != nil {
				return nil, notShown(err)
			}
			return og.Game(rep)
		})
		serve(w, b, err, "86400")
	})
	mux.HandleFunc("GET /og/p/{file}", func(w http.ResponseWriter, r *http.Request) {
		handle, ok := strings.CutSuffix(r.PathValue("file"), ".png")
		if !ok {
			http.NotFound(w, r)
			return
		}
		b, err := cache.get("p/"+strings.ToLower(handle), ogProfileTTL, func() ([]byte, error) {
			p, err := st.Profile(r.Context(), handle)
			if err != nil {
				return nil, notShown(err)
			}
			return og.Profile(p)
		})
		serve(w, b, err, "600")
	})
}

// errNotShown is a preview that does not exist (no such game, still live,
// no such captain): a plain 404, not worth logging.
var errNotShown = errors.New("no preview")

func notShown(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, store.ErrNotFound) || errors.Is(err, match.ErrLive) {
		return errNotShown
	}
	return err
}

// ogMeta is the link-preview <meta> for a page, or "" for none.
func ogMeta(public, urlPath string) string {
	var title, img string
	if id, ok := strings.CutPrefix(urlPath, "/g/"); ok && id != "" && !strings.Contains(id, "/") {
		title, img = "battlesship · game "+id, "/og/g/"+url.PathEscape(id)+".png"
	} else if h, ok := strings.CutPrefix(urlPath, "/u/"); ok && h != "" && !strings.Contains(h, "/") {
		title, img = h+" · battlesship", "/og/p/"+url.PathEscape(h)+".png"
	} else {
		return ""
	}
	e := html.EscapeString
	return `<meta property="og:title" content="` + e(title) + `" />` +
		`<meta property="og:image" content="` + e(public+img) + `" />` +
		`<meta property="og:image:width" content="1200" /><meta property="og:image:height" content="630" />` +
		`<meta name="twitter:card" content="summary_large_image" />`
}
