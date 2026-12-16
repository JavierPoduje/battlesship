package obs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/getsentry/sentry-go"
)

// Sentry starts error reporting when dsn is set and wraps h so every
// error-level log line becomes a Sentry event (panics in HTTP handlers and
// SSH sessions are logged at error level, so they arrive too). The returned
// func flushes pending events on shutdown. With no dsn, h is returned as is.
//
// shortcut: errors only, no tracing or performance data, so the free quota
// lasts; a panic on a goroutine outside a handler still kills the process
// unreported (Fly restarts it and the log keeps the trace).
func Sentry(dsn, release string, h slog.Handler) (slog.Handler, func(), error) {
	if dsn == "" {
		return h, func() {}, nil
	}
	if err := sentry.Init(sentry.ClientOptions{Dsn: dsn, Release: release, AttachStacktrace: true}); err != nil {
		return h, func() {}, fmt.Errorf("sentry: %w", err)
	}
	return sentryHandler{Handler: h}, func() { sentry.Flush(2 * time.Second) }, nil
}

type sentryHandler struct {
	slog.Handler
	attrs []slog.Attr
}

func (s sentryHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		ev := sentry.NewEvent()
		ev.Level = sentry.LevelError
		ev.Message = r.Message
		extra := map[string]any{}
		add := func(a slog.Attr) bool { extra[a.Key] = a.Value.String(); return true }
		for _, a := range s.attrs {
			add(a)
		}
		r.Attrs(add)
		ev.Contexts = map[string]sentry.Context{"log": extra}
		sentry.CaptureEvent(ev)
	}
	return s.Handler.Handle(ctx, r)
}

func (s sentryHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return sentryHandler{Handler: s.Handler.WithAttrs(as), attrs: append(append([]slog.Attr{}, s.attrs...), as...)}
}

func (s sentryHandler) WithGroup(name string) slog.Handler {
	return sentryHandler{Handler: s.Handler.WithGroup(name), attrs: s.attrs}
}
