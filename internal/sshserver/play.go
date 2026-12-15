package sshserver

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2/bubbletea"
	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/hub"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/tui"
)

// Accounts is what SSH needs from the store: keys are logins.
type Accounts interface {
	AccountByKey(ctx context.Context, fingerprint string) (id, handle string, ok bool, err error)
	Claim(ctx context.Context, handle, fingerprint, publicKey string) (id string, err error)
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
			s.log.Warn("client too slow, closing", "player", id.ID)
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
