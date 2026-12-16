package sshserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/ssh"
	"charm.land/wish/v2"

	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// Stats is the public record the terminal shows.
type Stats interface {
	Leaderboard(ctx context.Context, pool game.Mode) (proto.Leaderboard, error)
	Profile(ctx context.Context, handle string) (proto.Profile, error)
	Replay(ctx context.Context, id string) (proto.Replay, error)
}

// record answers `top [classic|salvo] [--json]` and `stats NAME [--json]`
// as plain text (or JSON), safe to pipe.
func (s *Server) record(sess ssh.Session, args []string) error {
	if s.cfg.Stats == nil {
		return errors.New("the record is not available on this server")
	}
	asJSON := slices.Contains(args, "--json")
	args = slices.DeleteFunc(slices.Clone(args[1:]), func(a string) bool { return a == "--json" })
	ctx := sess.Context()
	var doc any
	var text string
	switch sess.Command()[0] {
	case "top":
		pool := game.Classic
		if len(args) > 0 {
			m, ok := game.ParseMode(args[0])
			if !ok {
				return fmt.Errorf("no pool %q: classic or salvo", args[0])
			}
			pool = m
		}
		lb, err := s.cfg.Stats.Leaderboard(ctx, pool)
		if err != nil {
			return err
		}
		doc, text = lb, topText(lb)
	case "stats":
		if len(args) != 1 {
			return errors.New("usage: " + design.Copy.AppSshCommand() + " stats NAME [--json]")
		}
		p, err := s.cfg.Stats.Profile(ctx, args[0])
		if errors.Is(err, store.ErrNotFound) {
			return errors.New(design.Copy.ProfileNotFound(plain(args[0])))
		}
		if err != nil {
			return err
		}
		doc, text = p, s.statsText(p)
	}
	if asJSON {
		b, _ := json.MarshalIndent(doc, "", "  ")
		text = string(b)
	}
	wish.Println(sess, text)
	return nil
}

// plain drops control characters: the output goes straight to a terminal.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

func topText(lb proto.Leaderboard) string {
	lines := []string{design.Copy.TopTitle(strings.ToUpper(lb.Pool[:1]) + lb.Pool[1:]), ""}
	if len(lb.Rows) == 0 {
		return strings.Join(append(lines, design.Copy.TopEmpty()), "\n")
	}
	lines = append(lines, design.Copy.TopColumns())
	for _, r := range lb.Rows {
		lines = append(lines, fmt.Sprintf(" %3d  %-18s %6d %6d %6d", r.Rank, plain(r.Handle), r.Rating, r.Wins, r.Losses))
	}
	return strings.Join(lines, "\n")
}

func (s *Server) statsText(p proto.Profile) string {
	lines := []string{plain(p.Handle) + " · since " + time.UnixMilli(p.Since).UTC().Format("2 Jan 2006"), ""}
	for _, ps := range p.Pools {
		r := strconv.Itoa(ps.Rating)
		if ps.Provisional {
			r += "?"
		}
		line := fmt.Sprintf("%-8s %-6s %3dW %3dL", ps.Pool, r, ps.Wins, ps.Losses)
		if ps.Rank > 0 {
			line += "  #" + strconv.Itoa(ps.Rank)
		}
		lines = append(lines, line)
	}
	if len(p.Pools) == 0 {
		lines = append(lines, design.Copy.ProfileUnrated())
	}
	if p.Games > 0 {
		lines = append(lines, "", design.Copy.ProfileGames(strconv.Itoa(p.Games), strconv.Itoa(p.Accuracy), strconv.FormatFloat(p.ShotsToWin, 'f', 1, 64)))
	}
	if len(p.Recent) > 0 {
		lines = append(lines, "", strings.ToLower(design.Copy.ProfileRecent()))
	}
	for _, g := range p.Recent[:min(len(p.Recent), 10)] {
		delta := ""
		if g.Rated && g.Delta != 0 {
			delta = fmt.Sprintf("%+d", g.Delta)
		}
		lines = append(lines, fmt.Sprintf("  %-4s  %-16s %4s  %-7s  %s", g.Result, plain(g.Opponent), delta, g.Pool, s.cfg.PublicURL+"/g/"+g.ID))
	}
	return strings.Join(lines, "\n")
}
