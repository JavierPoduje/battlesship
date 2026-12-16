package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// Stats is the public record: leaderboards, profiles and replays.
type Stats interface {
	Leaderboard(ctx context.Context, pool game.Mode) (proto.Leaderboard, error)
	Profile(ctx context.Context, handle string) (proto.Profile, error)
	Replay(ctx context.Context, id string) (proto.Replay, error)
}

// statsRoutes serves the public record. Nothing here needs signing in.
func statsRoutes(mux *http.ServeMux, st Stats, log interface{ Error(string, ...any) }) {
	answer := func(w http.ResponseWriter, v any, err error) {
		switch {
		case errors.Is(err, store.ErrNotFound):
			fail(w, http.StatusNotFound, "not found")
		case errors.Is(err, match.ErrLive):
			fail(w, http.StatusNotFound, "that game is still being played: watch it live instead")
		case err != nil:
			log.Error("stats", "err", err)
			fail(w, http.StatusInternalServerError, "something went wrong")
		default:
			writeJSON(w, http.StatusOK, v)
		}
	}
	mux.HandleFunc("GET /api/v1/top/{pool}", func(w http.ResponseWriter, r *http.Request) {
		pool, ok := game.ParseMode(r.PathValue("pool"))
		if !ok {
			fail(w, http.StatusNotFound, "no such pool: classic or salvo")
			return
		}
		lb, err := st.Leaderboard(r.Context(), pool)
		answer(w, lb, err)
	})
	mux.HandleFunc("GET /api/v1/players/{handle}", func(w http.ResponseWriter, r *http.Request) {
		p, err := st.Profile(r.Context(), r.PathValue("handle"))
		answer(w, p, err)
	})
	mux.HandleFunc("GET /api/v1/games/{id}", func(w http.ResponseWriter, r *http.Request) {
		g, err := st.Replay(r.Context(), r.PathValue("id"))
		answer(w, g, err)
	})
}

// statusRoute serves /api/v1/status. The database is checked live with a
// short timeout, so a slow database shows as down rather than hanging.
func statusRoute(mux *http.ServeMux, version string, ping func(context.Context) error, presence func() proto.Presence) {
	started := time.Now()
	mux.HandleFunc("GET /api/v1/status", func(w http.ResponseWriter, r *http.Request) {
		st := proto.Status{Version: version, Up: int64(time.Since(started).Seconds()), Database: true}
		if ping != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			st.Database = ping(ctx) == nil
			cancel()
		}
		if presence != nil {
			st.Players = presence()
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, st)
	})
}
