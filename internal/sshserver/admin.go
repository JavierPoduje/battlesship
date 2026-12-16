package sshserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/ssh"
	"charm.land/wish/v2"
	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// Moderation is what `admin` and `report` need from storage.
type Moderation interface {
	IsAdmin(ctx context.Context, id string) (bool, error)
	SetBanned(ctx context.Context, handle string, banned bool) (string, error)
	AccountID(ctx context.Context, handle string) (string, error)
	Rename(ctx context.Context, id, handle string) error
	FileReport(ctx context.Context, reporter, target, reason string) error
	OpenReports(ctx context.Context) ([]store.Report, error)
	ResolveReport(ctx context.Context, id int64) error
}

var errNotAdmin = errors.New("unknown command \"admin\"")

const maxReason = 280

// signedIn is the account of the session's key, or an error for guests.
func (s *Server) signedIn(sess ssh.Session) (string, error) {
	key := sess.PublicKey()
	if key == nil || s.cfg.Accounts == nil {
		return "", errors.New("sign in first: claim a callsign in the game, with an SSH key")
	}
	id, _, ok, err := s.cfg.Accounts.AccountByKey(sess.Context(), gossh.FingerprintSHA256(key))
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("sign in first: claim a callsign in the game, with an SSH key")
	}
	return id, nil
}

// report is `report NAME REASON...`: any signed-in captain may file one.
func (s *Server) report(sess ssh.Session, args []string) error {
	if s.cfg.Moderation == nil {
		return errors.New("reports are not available on this server")
	}
	if len(args) < 3 {
		return errors.New("usage: " + design.Copy.AppSshCommand() + " report NAME REASON")
	}
	who, err := s.signedIn(sess)
	if err != nil {
		return err
	}
	reason := plain(strings.Join(args[2:], " "))
	if len(reason) > maxReason {
		reason = reason[:maxReason]
	}
	err = s.cfg.Moderation.FileReport(sess.Context(), who, auth.NormalizeCallsign(args[1]), reason)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no captain called %q", plain(args[1]))
	}
	if err != nil {
		return err
	}
	wish.Println(sess, "reported: thank you, an admin will look at it")
	return nil
}

// admin is `admin SUBCOMMAND`, for accounts with is_admin set. Anyone else
// sees the same answer as for an unknown command, so it reveals nothing.
func (s *Server) admin(sess ssh.Session, args []string) error {
	if s.cfg.Moderation == nil {
		return errNotAdmin
	}
	who, err := s.signedIn(sess)
	if err != nil {
		return errNotAdmin
	}
	ctx := sess.Context()
	if ok, err := s.cfg.Moderation.IsAdmin(ctx, who); err != nil || !ok {
		return errNotAdmin
	}
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	s.log.Info("admin", "by", who, "command", strings.Join(args[1:], " "))
	m := s.cfg.Moderation
	switch {
	case sub == "conns" && len(args) == 2:
		if s.cfg.Hub == nil {
			return errors.New("no hub")
		}
		wish.Println(sess, connsText(s.cfg.Hub.Conns(), time.Now()))
	case (sub == "ban" || sub == "unban") && len(args) == 3:
		id, err := m.SetBanned(ctx, auth.NormalizeCallsign(args[2]), sub == "ban")
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no captain called %q", plain(args[2]))
		}
		if err != nil {
			return err
		}
		if sub == "ban" && s.cfg.Hub != nil {
			s.cfg.Hub.Kick(id, "banned", "this callsign has been banned")
		}
		wish.Println(sess, sub+"ned "+plain(args[2]))
	case sub == "rename" && len(args) == 4:
		to := auth.NormalizeCallsign(args[3])
		if err := auth.ValidateCallsign(to); err != nil {
			return err
		}
		id, err := m.AccountID(ctx, auth.NormalizeCallsign(args[2]))
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no captain called %q", plain(args[2]))
		}
		if err != nil {
			return err
		}
		if err := m.Rename(ctx, id, to); err != nil {
			return err
		}
		if s.cfg.Hub != nil { // their sessions still carry the old name
			s.cfg.Hub.Kick(id, "renamed", "an admin renamed you to "+to+": reconnect")
		}
		wish.Println(sess, "renamed "+plain(args[2])+" to "+to)
	case sub == "reports" && len(args) == 2:
		rs, err := m.OpenReports(ctx)
		if err != nil {
			return err
		}
		wish.Println(sess, reportsText(rs))
	case sub == "resolve" && len(args) == 3:
		n, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil {
			return errors.New("resolve takes a report number")
		}
		if err := m.ResolveReport(ctx, n); errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no open report %d", n)
		} else if err != nil {
			return err
		}
		wish.Println(sess, "resolved "+args[2])
	default:
		wish.Println(sess, adminHelp())
	}
	return nil
}

func adminHelp() string {
	c := design.Copy.AppSshCommand() + " admin"
	return strings.Join([]string{
		"  " + c + " conns              who is connected",
		"  " + c + " reports            open reports",
		"  " + c + " resolve N          close report N",
		"  " + c + " ban NAME           ban a callsign and disconnect it",
		"  " + c + " unban NAME         lift a ban",
		"  " + c + " rename NAME NEW    change a callsign",
	}, "\n")
}

func connsText(cs []hub.ConnInfo, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d connected\n", len(cs))
	for _, c := range cs {
		where := "-"
		if c.Match != "" {
			where = c.Match
			if c.Seat < 0 {
				where += " (watching)"
			}
		}
		fmt.Fprintf(&b, "  %-4s %-18s %-8s %s\n", c.Kind, plain(c.Label), now.Sub(c.Since).Round(time.Second), where)
	}
	return strings.TrimRight(b.String(), "\n")
}

func reportsText(rs []store.Report) string {
	if len(rs) == 0 {
		return "no open reports"
	}
	var b strings.Builder
	for _, r := range rs {
		by := r.Reporter
		if by == "" {
			by = "(deleted)"
		}
		fmt.Fprintf(&b, "#%d  %s  %s → %s: %s\n", r.ID, r.Created.UTC().Format("2006-01-02 15:04"), plain(by), plain(r.Target), plain(r.Reason))
	}
	return strings.TrimRight(b.String(), "\n")
}
