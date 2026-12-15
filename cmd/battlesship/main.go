// Command battlesship is the whole game in one process: the SSH server, the
// HTTP server and the embedded web client. Terminal and browser players meet
// in the same memory, with no broker in between.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/JavierPoduje/battlesship/internal/clock"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/obs"
	"github.com/JavierPoduje/battlesship/internal/server"
	"github.com/JavierPoduje/battlesship/internal/sshserver"
	"github.com/JavierPoduje/battlesship/internal/store"
	"github.com/JavierPoduje/battlesship/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "battlesship:", err)
		os.Exit(1)
	}
}

func run() error {
	log := newLogger()
	slog.SetDefault(log)

	hostKey, err := hostKeyPEM()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, closeStore, err := openStore(ctx, log)
	if err != nil {
		return err
	}
	defer closeStore()
	h := hub.New(hub.Options{Clock: clock.Real{}, Store: st, Logger: log, Exhibition: os.Getenv("EXHIBITION") != "off"})
	publicURL := env("PUBLIC_URL", "http://localhost:8080")
	if err := h.Restore(ctx); err != nil {
		return fmt.Errorf("restore live matches: %w", err)
	}

	sshSrv, err := sshserver.New(sshserver.Config{
		Addr:        env("SSH_ADDR", ":2222"),
		HostKeyPEM:  hostKey,
		HostKeyPath: env("SSH_HOST_KEY_PATH", ".data/ssh_host_ed25519"),
		Version:     version,
		Logger:      log,
		Hub:         h,
		Accounts:    st,
		PublicURL:   publicURL,
		Stats:       st,
	})
	if err != nil {
		return err
	}
	httpSrv := server.New(server.Config{
		Addr:      env("HTTP_ADDR", ":8080"),
		Version:   version,
		Static:    web.Dist(),
		Logger:    log,
		Hub:       h,
		Accounts:  st,
		Stats:     st,
		PublicURL: publicURL,
		// Sign-in with GitHub is on when its OAuth app is configured. The
		// endpoint overrides exist for the e2e test's fake GitHub.
		GitHub: server.GitHub{
			ClientID: os.Getenv("GITHUB_CLIENT_ID"), ClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"),
			AuthURL: os.Getenv("GITHUB_AUTH_URL"), TokenURL: os.Getenv("GITHUB_TOKEN_URL"),
			APIURL: os.Getenv("GITHUB_API_URL"), KeysURL: os.Getenv("GITHUB_KEYS_URL"),
		},
	})

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { h.Run(gctx); return nil })
	g.Go(sshSrv.ListenAndServe)
	g.Go(httpSrv.ListenAndServe)
	// Metrics listen on their own port, which only Fly's scraper reaches.
	metrics := &http.Server{Addr: env("METRICS_ADDR", ":9091"), Handler: obs.Metrics(h), ReadHeaderTimeout: 5 * time.Second}
	g.Go(func() error {
		if err := metrics.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Error("metrics", "err", err) // the game goes on without them
		}
		return nil
	})
	g.Go(func() error {
		<-gctx.Done()
		log.Info("shutting down")
		h.Shutdown() // freeze and store every live match's clocks first
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return errors.Join(httpSrv.Shutdown(shutdownCtx), sshSrv.Shutdown(shutdownCtx), metrics.Shutdown(shutdownCtx))
	})
	log.Info("battlesship started", "version", version)
	return g.Wait()
}

// openStore connects to Postgres when DATABASE_URL is set: migrations run
// over DATABASE_URL_DIRECT (Neon's unpooled endpoint; falls back to
// DATABASE_URL), queries over the pooled DATABASE_URL. Without it (local
// development) matches live in memory and vanish on restart.
// accountStore is everything the server needs from storage.
type accountStore interface {
	hub.Store
	sshserver.Accounts
	server.Accounts
	server.Stats
}

func openStore(ctx context.Context, log *slog.Logger) (accountStore, func(), error) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Warn("DATABASE_URL not set: using the in-memory store")
		return store.NewMemory(), func() {}, nil
	}
	if err := store.Migrate(ctx, env("DATABASE_URL_DIRECT", url)); err != nil {
		return nil, nil, fmt.Errorf("migrate: %w", err)
	}
	pg, err := store.Open(ctx, url)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to the database: %w", err)
	}
	return pg, pg.Close, nil
}

// hostKeyPEM reads the production host key from SSH_HOST_KEY (base64 PEM, so
// it survives secret stores that mangle newlines). Empty means development:
// the server generates and reuses a key file instead.
func hostKeyPEM() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("SSH_HOST_KEY"))
	if raw == "" {
		return nil, nil
	}
	pem, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("SSH_HOST_KEY must be base64-encoded PEM: %w", err)
	}
	return pem, nil
}

func newLogger() *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if os.Getenv("LOG_FORMAT") == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
