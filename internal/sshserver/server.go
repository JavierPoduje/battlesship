// Package sshserver serves battlesship over SSH: interactive sessions get the
// Bubble Tea client, sessions with a command (`ssh battlesship.com version`)
// get plain text that can be piped.
package sshserver

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"strings"
	"time"

	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/ratelimiter"
	"charm.land/wish/v2/recover"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"

	"github.com/JavierPoduje/battlesship/internal/design"
	"github.com/JavierPoduje/battlesship/internal/hub"
)

// Config holds everything the SSH server needs from the environment.
type Config struct {
	Addr string
	// HostKeyPEM is the server's private host key. In production it comes
	// from a secret, so the fingerprint never changes across deploys.
	HostKeyPEM []byte
	// HostKeyPath is used in development: generated on first run, then reused.
	HostKeyPath string
	Version     string
	MaxPerIP    int
	MaxTotal    int
	// NoPerIPLimits lifts the per-address caps, for load tests from one
	// machine (PER_IP_LIMITS=off). The total cap stays.
	NoPerIPLimits bool
	Logger        *slog.Logger
	// Hub is where sessions play; nil serves the TUI unconnected (tests).
	Hub *hub.Hub
	// Accounts links SSH keys to callsigns; nil means everyone is a guest.
	Accounts Accounts
	// PublicURL is the web address "open in browser" links point at.
	PublicURL string
	// Stats serves the leaderboard, profiles and replays; nil: none.
	Stats Stats
	// Moderation backs `report` and `admin`; nil turns both off.
	Moderation Moderation
}

// sessionRate is how fast one IP may open sessions after a burst of 10.
var sessionRate = rate.Every(time.Second)

// Server wraps the Wish server with battlesship's middleware.
type Server struct {
	cfg     Config
	ssh     *ssh.Server
	limiter *connLimiter
	log     *slog.Logger
}

// New builds the server; call ListenAndServe to start it.
func New(cfg Config) (*Server, error) {
	if cfg.MaxPerIP == 0 {
		cfg.MaxPerIP = 5
	}
	if cfg.MaxTotal == 0 {
		cfg.MaxTotal = 5000
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	perIPRate := sessionRate
	if cfg.NoPerIPLimits {
		cfg.MaxPerIP, perIPRate = cfg.MaxTotal, rate.Inf
	}
	s := &Server{cfg: cfg, limiter: newConnLimiter(cfg.MaxPerIP, cfg.MaxTotal), log: cfg.Logger.With("component", "ssh")}

	var hostKey ssh.Option
	switch {
	case len(cfg.HostKeyPEM) > 0:
		hostKey = wish.WithHostKeyPEM(cfg.HostKeyPEM)
	case cfg.HostKeyPath != "":
		hostKey = wish.WithHostKeyPath(cfg.HostKeyPath)
	default:
		return nil, errors.New("sshserver: a host key is required (HostKeyPEM or HostKeyPath)")
	}

	srv, err := wish.NewServer(
		wish.WithAddress(cfg.Addr),
		hostKey,
		wish.WithVersion("battlesship"),
		// Every key is welcome: an unknown key is a guest who may later claim
		// a callsign. Clients without a key fall back to keyboard-interactive
		// and play as a guest.
		wish.WithPublicKeyAuth(func(ssh.Context, ssh.PublicKey) bool { return true }),
		wish.WithKeyboardInteractiveAuth(func(ssh.Context, gossh.KeyboardInteractiveChallenge) bool { return true }),
		wish.WithIdleTimeout(30*time.Minute),
		wish.WithMaxTimeout(6*time.Hour),
		// Middleware runs last-to-first: recover wraps everything.
		wish.WithMiddleware(
			s.route(),
			ratelimiter.Middleware(ratelimiter.NewRateLimiter(perIPRate, 10, 10_000)),
			s.logSessions(),
			recover.MiddlewareWithLogger(slog.NewLogLogger(s.log.Handler(), slog.LevelError)),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("sshserver: %w", err)
	}
	srv.ConnCallback = func(_ ssh.Context, conn net.Conn) net.Conn { return s.limiter.wrap(conn) }
	srv.HandshakeTimeout = 10 * time.Second
	s.ssh = srv
	return s, nil
}

// ListenAndServe blocks until the server stops. A clean shutdown returns nil.
func (s *Server) ListenAndServe() error {
	s.log.Info("listening", "addr", s.cfg.Addr)
	err := s.ssh.ListenAndServe()
	if errors.Is(err, ssh.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown stops accepting connections and waits for sessions to end or ctx
// to expire, then closes whatever is left.
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.ssh.Shutdown(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		return s.ssh.Close()
	}
	return err
}

// route sends interactive sessions to the TUI and commands to text handlers.
func (s *Server) route() wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			args := sess.Command()
			_, _, hasPTY := sess.Pty()
			if hasPTY && interactive(args) {
				s.play(sess, args, next)
				return
			}
			s.command(sess, args)
			next(sess)
		}
	}
}

// interactive says whether a command opens the game.
func interactive(args []string) bool {
	switch len(args) {
	case 0:
		return true
	case 1:
		return args[0] == "ascii"
	case 2:
		return args[0] == "join" || args[0] == "watch" || args[0] == "replay"
	}
	return false
}

// command answers non-interactive invocations. Output is plain text with no
// escape codes, so it is safe to pipe.
func (s *Server) command(sess ssh.Session, args []string) {
	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	switch name {
	case "version":
		wish.Println(sess, "battlesship "+s.cfg.Version)
	case "login":
		if len(args) != 2 {
			wish.Errorln(sess, "usage: "+design.Copy.AppSshCommand()+" login CODE")
			_ = sess.Exit(2)
			return
		}
		if err := s.login(sess, args[1]); err != nil {
			wish.Errorln(sess, err.Error())
			_ = sess.Exit(1)
			return
		}
	case "top", "stats":
		if err := s.record(sess, args); err != nil {
			wish.Errorln(sess, err.Error())
			_ = sess.Exit(1)
			return
		}
	case "report", "admin":
		run := s.report
		if name == "admin" {
			run = s.admin
		}
		if err := run(sess, args); err != nil {
			if errors.Is(err, errNotAdmin) {
				wish.Errorln(sess, fmt.Sprintf("unknown command %q\n\n%s", name, help()))
				_ = sess.Exit(2)
				return
			}
			wish.Errorln(sess, err.Error())
			_ = sess.Exit(1)
			return
		}
	case "", "help":
		wish.Println(sess, help())
	default:
		wish.Errorln(sess, fmt.Sprintf("unknown command %q\n\n%s", name, help()))
		_ = sess.Exit(2)
		return
	}
	_ = sess.Exit(0)
}

func help() string {
	return strings.Join([]string{
		design.Copy.AppName() + " · " + design.Copy.AppTagline(),
		design.Copy.AppMadeBy() + " " + design.Copy.AppAuthor() + " · " + design.Copy.AppAuthorSite(),
		design.Copy.AppReportAsk(design.Copy.AppReportAddress()),
		"",
		"  " + design.Copy.AppSshCommand() + "            play (needs a terminal: ssh -t)",
		"  " + design.Copy.AppSshCommand() + " ascii      play with plain ASCII glyphs",
		"  " + design.Copy.AppSshCommand() + " join CODE  join a friend's private room",
		"  " + design.Copy.AppSshCommand() + " watch ID   watch a live game",
		"  " + design.Copy.AppSshCommand() + " replay ID  replay a finished game",
		"  " + design.Copy.AppSshCommand() + " top [classic|salvo] [--json]   the leaderboard",
		"  " + design.Copy.AppSshCommand() + " stats NAME [--json]            a captain's record",
		"  " + design.Copy.AppSshCommand() + " login CODE sign in a browser (the code is on battlesship.com/signin)",
		"  " + design.Copy.AppSshCommand() + " report NAME REASON  report a captain to the admins",
		"  " + design.Copy.AppSshCommand() + " version    print the server version",
		"  " + design.Copy.AppSshCommand() + " help       this message",
	}, "\n")
}

// logSessions records one line per session with its duration.
func (s *Server) logSessions() wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			start := time.Now()
			_, _, pty := sess.Pty()
			attrs := []any{
				"remote", remoteIP(sess.RemoteAddr()),
				"client", sess.Context().ClientVersion(),
				"pty", pty,
				"command", logged(sess.Command()),
			}
			if key := sess.PublicKey(); key != nil {
				attrs = append(attrs, "key", gossh.FingerprintSHA256(key))
			}
			s.log.Info("session start", attrs...)
			next(sess)
			s.log.Info("session end", append(attrs, "duration", time.Since(start).Round(time.Millisecond))...)
		}
	}
}

// wantsASCII honours an explicit `ascii` argument and terminals known to lack
// the Unicode glyphs.
func wantsASCII(sess ssh.Session) bool {
	if args := sess.Command(); len(args) == 1 && args[0] == "ascii" {
		return true
	}
	pty, _, _ := sess.Pty()
	switch pty.Term {
	case "dumb", "linux", "vt100", "vt220":
		return true
	}
	return false
}

// sessionSeed gives each session a different but reproducible animation.
func sessionSeed(sess ssh.Session) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(sess.Context().SessionID()))
	return h.Sum64()
}

// logged is a command as the log shows it: a sign-in code is a secret for
// its two minutes, so login keeps only its name.
func logged(cmd []string) string {
	if len(cmd) > 0 && cmd[0] == "login" {
		return "login"
	}
	return strings.Join(cmd, " ")
}
