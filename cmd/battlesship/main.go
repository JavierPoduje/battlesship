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
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/JavierPoduje/battlesship/internal/auth"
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
	log, flush := newLogger()
	slog.SetDefault(log)
	err := run(log)
	if err != nil {
		log.Error("battlesship stopped", "err", err)
	}
	flush()
	if err != nil {
		fmt.Fprintln(os.Stderr, "battlesship:", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	if len(os.Args) == 3 && os.Args[1] == "make-admin" {
		return makeAdmin(os.Args[2])
	}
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
		Moderation:  st,
		// Each terminal costs ~1 MB of renderer buffers: the cap keeps a
		// full house from running the machine out of memory.
		MaxTotal: envInt("SSH_MAX_TOTAL", 0),
		// Only for load tests from one machine; never set in production.
		NoPerIPLimits: os.Getenv("PER_IP_LIMITS") == "off",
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
		// Only for load and e2e tests from one machine; never in production.
		NoPerIPLimits: os.Getenv("PER_IP_LIMITS") == "off",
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
	sshserver.Moderation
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

// makeAdmin grants admin to a callsign, run on the server with
// `fly ssh console -C "/battlesship make-admin NAME"` so the database
// URL never leaves the machine.
func makeAdmin(name string) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("make-admin needs DATABASE_URL")
	}
	pg, err := store.Open(context.Background(), url)
	if err != nil {
		return err
	}
	defer pg.Close()
	ok, err := pg.MakeAdminByHandle(context.Background(), auth.NormalizeCallsign(name))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no account called %q", name)
	}
	fmt.Println(name, "is now an admin")
	return nil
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

// newLogger writes to stdout and, when SENTRY_DSN is set, sends error lines
// to Sentry; call the returned func before exiting.
func newLogger() (*slog.Logger, func()) {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	var h slog.Handler = slog.NewTextHandler(os.Stdout, opts)
	if os.Getenv("LOG_FORMAT") == "json" {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	h, flush, err := obs.Sentry(os.Getenv("SENTRY_DSN"), version, h)
	log := slog.New(h)
	if err != nil {
		log.Warn("error reporting off", "err", err)
	}
	return log, flush
}

func envInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return fallback
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
