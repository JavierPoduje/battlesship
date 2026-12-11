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
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/JavierPoduje/battlesship/internal/server"
	"github.com/JavierPoduje/battlesship/internal/sshserver"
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

	sshSrv, err := sshserver.New(sshserver.Config{
		Addr:        env("SSH_ADDR", ":2222"),
		HostKeyPEM:  hostKey,
		HostKeyPath: env("SSH_HOST_KEY_PATH", ".data/ssh_host_ed25519"),
		Version:     version,
		Logger:      log,
	})
	if err != nil {
		return err
	}
	httpSrv := server.New(server.Config{
		Addr:    env("HTTP_ADDR", ":8080"),
		Version: version,
		Static:  web.Dist(),
		Logger:  log,
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	g, gctx := errgroup.WithContext(ctx)
	g.Go(sshSrv.ListenAndServe)
	g.Go(httpSrv.ListenAndServe)
	g.Go(func() error {
		<-gctx.Done()
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return errors.Join(httpSrv.Shutdown(shutdownCtx), sshSrv.Shutdown(shutdownCtx))
	})
	log.Info("battlesship started", "version", version)
	return g.Wait()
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
