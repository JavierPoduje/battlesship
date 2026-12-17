// Package server is the HTTP side of battlesship: the embedded web client,
// health checks, the WebSocket game endpoint and (later) the REST API.
package server

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/proto"
)

// Config holds what the HTTP server needs.
type Config struct {
	Addr    string
	Version string
	Static  fs.FS
	Logger  *slog.Logger
	Hub     *hub.Hub // nil: no game endpoint (tests of static serving)
	// Accounts enables sign-in; nil serves guests only.
	Accounts Accounts
	GitHub   GitHub
	// PublicURL is where the site is reached, for OAuth callbacks.
	PublicURL string
	// Stats serves leaderboards, profiles and replays; nil: none.
	Stats Stats
	// NoPerIPLimits turns off rate limiting, for tests from one machine.
	NoPerIPLimits bool
}

// Server is the HTTP server.
type Server struct {
	http *http.Server
	log  *slog.Logger
}

// New builds the server and its routes.
func New(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	log := cfg.Logger.With("component", "http")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok " + cfg.Version + "\n"))
	})
	id := &web{
		accounts: cfg.Accounts, github: cfg.GitHub.withDefaults(), public: cfg.PublicURL, log: log,
		client: &http.Client{Timeout: 10 * time.Second}, offers: map[string]keyOffer{},
	}
	if cfg.GitHub.ClientID == "" {
		id.github.ClientID = ""
	}
	if cfg.Accounts != nil {
		id.routes(mux)
	}
	if cfg.Stats != nil {
		statsRoutes(mux, cfg.Stats, log)
		ogRoutes(mux, cfg.Stats, log)
	}
	var presence func() proto.Presence
	if cfg.Hub != nil {
		mux.Handle("GET /ws", wsHandler(cfg.Hub, id.wsIdentity))
		presence = cfg.Hub.Presence
	}
	var ping func(context.Context) error
	if p, ok := cfg.Stats.(interface{ Ping(context.Context) error }); ok {
		ping = p.Ping
	}
	statusRoute(mux, cfg.Version, ping, presence)
	reportRoute(mux, cfg.Version, cfg.PublicURL)
	mux.Handle("GET /", spa(cfg.Static, cfg.PublicURL))

	return &Server{
		log: log,
		http: &http.Server{
			Addr:              cfg.Addr,
			Handler:           securityHeaders(logRequests(log, rateLimit(mux, cfg.NoPerIPLimits))),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			IdleTimeout:       120 * time.Second,
			// Handler panics are logged here; error level reaches Sentry.
			ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelError),
		},
	}
}

// Handler exposes the root handler for tests.
func (s *Server) Handler() http.Handler { return s.http.Handler }

// ListenAndServe blocks until the server stops. A clean shutdown returns nil.
func (s *Server) ListenAndServe() error {
	s.log.Info("listening", "addr", s.http.Addr)
	err := s.http.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown drains in-flight requests until ctx expires.
func (s *Server) Shutdown(ctx context.Context) error { return s.http.Shutdown(ctx) }

// spa serves the built client. Files that exist are served directly; any other
// path gets index.html so the client router can handle it. Vite fingerprints
// everything under /assets/, so those are cached forever; index.html is never
// cached, so a deploy is picked up on the next load.
func spa(static fs.FS, public string) http.Handler {
	files := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if info, err := fs.Stat(static, p); err == nil && !info.IsDir() && p != "index.html" {
			if strings.HasPrefix(p, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			files.ServeHTTP(w, r)
			return
		}
		// Unknown paths with a file extension are real 404s, not routes.
		if path.Ext(p) != "" && p != "index.html" {
			http.NotFound(w, r)
			return
		}
		index, err := fs.ReadFile(static, "index.html")
		if err != nil {
			http.Error(w, "web client not built: run `make web`", http.StatusServiceUnavailable)
			return
		}
		if meta := ogMeta(public, path.Clean(r.URL.Path)); meta != "" {
			index = bytes.Replace(index, []byte(`<meta property="og:title" content="battlesship" />`), []byte(meta), 1)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

// securityHeaders applies a strict baseline to every response. The CSP allows
// no inline script; WebSocket connections go to the same origin.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains; preload")
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController and the WebSocket upgrade reach the
// connection underneath.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/healthz" {
			return
		}
		log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start).Round(time.Microsecond))
	})
}
