package sshserver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/bubbletea"
	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/game"
	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
	"github.com/JavierPoduje/battlesship/internal/tui"
)

// Accounts is what SSH needs from the store: keys are logins, and link
// codes join a terminal and a browser.
type Accounts interface {
	AccountByKey(ctx context.Context, fingerprint string) (id, handle string, ok bool, err error)
	Claim(ctx context.Context, handle, fingerprint, publicKey string) (id string, err error)
	AddKey(ctx context.Context, id, fingerprint, publicKey, comment string) error
	CreateSession(ctx context.Context, hash []byte, id, userAgent string, expires time.Time) error
	CreateLinkCode(ctx context.Context, c store.LinkCode) error
	PeekLinkCode(ctx context.Context, code, direction string) (account, handle string, ok bool, err error)
	ConsumeLinkCode(ctx context.Context, code, direction string) (store.LinkCode, error)
}

// relayDepth is how many server messages may wait for a slow terminal.
const relayDepth = 256

// relay is the hub's view of one terminal. Send never blocks the match: a
// client too slow to drain its buffer is disconnected and, on reconnecting,
// gets a fresh snapshot.
type relay struct {
	ch   chan proto.Envelope
	once sync.Once
	drop func()
}

// kickGrace lets a kicked player read why before the session ends.
const kickGrace = 2 * time.Second

// Close ends the session shortly, after the reason has been shown.
func (r *relay) Close() { time.AfterFunc(kickGrace, func() { r.once.Do(r.drop) }) }

func (r *relay) Send(e proto.Envelope) {
	select {
	case r.ch <- e:
	default:
		r.once.Do(r.drop)
	}
}

// identity is who an SSH session is: the account its key is linked to, or a
// guest. A guest with a key keeps the same id across sessions, so it can
// reconnect into its match.
func (s *Server) identity(sess ssh.Session) (proto.Identity, string) {
	key := sess.PublicKey()
	if key == nil {
		return guest(sess.Context().SessionID()), ""
	}
	fp := gossh.FingerprintSHA256(key)
	if s.cfg.Accounts != nil {
		id, handle, ok, err := s.cfg.Accounts.AccountByKey(sess.Context(), fp)
		if err != nil {
			s.log.Error("account lookup", "err", err)
		}
		if ok {
			return proto.Identity{ID: id, Label: handle}, fp
		}
	}
	return guest(fp), fp
}

func guest(seed string) proto.Identity {
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed))
	n := h.Sum64()
	return proto.Identity{ID: fmt.Sprintf("guest:%016x", n), Label: fmt.Sprintf("guest-%04d", n%10000), Guest: true}
}

// play runs the TUI for one session, connected to the hub.
func (s *Server) play(sess ssh.Session, args []string, next ssh.Handler) {
	id, fp := s.identity(sess)
	opts := tui.Options{ASCII: wantsASCII(sess), Seed: sessionSeed(sess), Identity: id, Fingerprint: fp}
	if len(args) == 2 {
		switch args[0] {
		case "join":
			opts.Join = strings.ToUpper(args[1])
		case "watch":
			opts.Watch = args[1]
		case "replay":
			opts.ReplayID = args[1]
		}
	}
	if st := s.cfg.Stats; st != nil {
		ctx := sess.Context()
		opts.Top = func(pool string) (proto.Leaderboard, error) {
			m, _ := game.ParseMode(pool)
			return st.Leaderboard(ctx, m)
		}
		opts.Profile = func(h string) (proto.Profile, error) { return st.Profile(ctx, h) }
		opts.Replay = func(id string) (proto.Replay, error) { return st.Replay(ctx, id) }
	}
	if !id.Guest && s.cfg.Accounts != nil {
		opts.OpenWeb = func() (string, error) {
			c := store.LinkCode{Code: auth.NewLinkCode(), Direction: store.SSHToWeb, Account: id.ID, Expires: time.Now().Add(auth.LinkTTL)}
			if err := s.cfg.Accounts.CreateLinkCode(sess.Context(), c); err != nil {
				return "", err
			}
			return s.cfg.PublicURL + "/link/" + c.Code, nil
		}
	}
	if s.cfg.Hub == nil { // tests of the SSH layer alone
		bubbletea.MiddlewareWithProgramHandler(func(sess ssh.Session) *tea.Program {
			return tea.NewProgram(tui.New(opts), bubbletea.MakeOptions(sess)...)
		})(next)(sess)
		return
	}

	r := &relay{ch: make(chan proto.Envelope, relayDepth)}
	var cur atomic.Pointer[hub.Session]
	opts.Send = func(m proto.Message) { s.cfg.Hub.Handle(cur.Load(), proto.Encode(0, m)) }
	if fp != "" && id.Guest && s.cfg.Accounts != nil {
		pub := strings.TrimSpace(string(gossh.MarshalAuthorizedKey(sess.PublicKey())))
		opts.Claim = func(handle string) (proto.Identity, error) {
			acct, err := s.cfg.Accounts.Claim(sess.Context(), handle, fp, pub)
			if err != nil {
				return proto.Identity{}, err
			}
			nid := proto.Identity{ID: acct, Label: handle}
			old := cur.Swap(s.cfg.Hub.Connect(nid, "ssh", r))
			s.cfg.Hub.Disconnect(old)
			s.log.Info("callsign claimed", "handle", handle)
			return nid, nil
		}
	}

	var program *tea.Program
	stop := make(chan struct{})
	bubbletea.MiddlewareWithProgramHandler(func(sess ssh.Session) *tea.Program {
		program = tea.NewProgram(tui.New(opts), bubbletea.MakeOptions(sess)...)
		r.drop = func() {
			s.log.Warn("closing session (too slow, or kicked)", "player", id.ID)
			program.Quit()
		}
		go func() { // the only goroutine that feeds the program server messages
			for {
				select {
				case e := <-r.ch:
					program.Send(tui.ServerMsg(e))
				case <-stop:
					return
				}
			}
		}()
		cur.Store(s.cfg.Hub.Connect(id, "ssh", r))
		return program
	})(func(sess ssh.Session) {
		s.cfg.Hub.Disconnect(cur.Load())
		close(stop)
		next(sess)
	})(sess)
}

// login is `ssh battlesship.com login CODE`: the key signs in the browser
// that shows CODE, or, when that browser is signed in already, this key is
// added to its account.
func (s *Server) login(sess ssh.Session, arg string) error {
	if s.cfg.Accounts == nil {
		return errors.New("sign-in is not available on this server")
	}
	key := sess.PublicKey()
	if key == nil {
		return errors.New("login needs an SSH key: run ssh-keygen -t ed25519, then try again")
	}
	ctx := sess.Context()
	code := auth.NormalizeLinkCode(arg)
	owner, ownerHandle, live, err := s.cfg.Accounts.PeekLinkCode(ctx, code, store.WebToSSH)
	if err != nil {
		return err
	}
	if !live {
		return errors.New("that code has expired or was already used: make a new one in the browser")
	}
	fp := gossh.FingerprintSHA256(key)
	id, handle, known, err := s.cfg.Accounts.AccountByKey(ctx, fp)
	if err != nil {
		return err
	}
	switch {
	case owner != "" && known && id != owner:
		return fmt.Errorf("this key belongs to %s, not %s", handle, ownerHandle)
	case owner == "" && !known:
		return errors.New("this key has no account yet: run `ssh battlesship.com`, press c to create one, then run this again")
	}
	// Someone could send a player their own code ("run this for a bonus"):
	// say what the code does and wait for a yes before it does it.
	if owner != "" {
		wish.Println(sess, "This adds this SSH key to the account "+ownerHandle+": the key will sign in as "+ownerHandle+".")
	} else {
		wish.Println(sess, "This signs a browser in as "+handle+", with full access to your account.")
	}
	wish.Print(sess, "Only continue for a code you just made yourself on battlesship.com. Type yes to continue: ")
	if !confirmed(ctx, sess) {
		wish.Println(sess)
		return errors.New("cancelled: nothing changed")
	}
	c, err := s.cfg.Accounts.ConsumeLinkCode(ctx, code, store.WebToSSH)
	if err != nil {
		return errors.New("that code has expired or was already used: make a new one in the browser")
	}
	if owner != "" {
		pub := strings.TrimSpace(string(gossh.MarshalAuthorizedKey(key)))
		if err := s.cfg.Accounts.AddKey(ctx, owner, fp, pub, "added with ssh login"); err != nil {
			return err
		}
		wish.Println(sess, "This key now signs in as "+ownerHandle+".")
		return nil
	}
	if err := s.cfg.Accounts.CreateSession(ctx, c.SessionHash, id, "signed in from a terminal", time.Now().Add(auth.SessionTTL)); err != nil {
		return err
	}
	wish.Println(sess, "Signed in as "+handle+". Your browser will catch up in a moment.")
	return nil
}

// confirmed reads one line from the player and reports whether it was
// "yes". No answer within a minute, or a closed input, is a no.
func confirmed(ctx context.Context, r io.Reader) bool {
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(io.LimitReader(r, 64)).ReadString('\n')
		line <- s
	}()
	select {
	case s := <-line:
		return strings.EqualFold(strings.TrimSpace(s), "yes")
	case <-time.After(time.Minute):
	case <-ctx.Done():
	}
	return false
}
