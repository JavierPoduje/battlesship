package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/match"
)

type memKey struct {
	Key
	account string
}

type memSession struct {
	WebSession
	account string
	expires time.Time
}

type memCode struct {
	LinkCode
	used bool
}

// The Memory twin of the identity methods in identity.go; the same tests
// run against both.

func (m *Memory) newAccountLocked(handle string, github int64) (string, error) {
	for _, a := range m.accounts {
		if strings.EqualFold(a.Handle, handle) {
			return "", auth.ErrCallsignTaken
		}
		if github != 0 && a.GitHubID == github {
			return "", ErrGitHubLinked
		}
	}
	m.nextID++
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", m.nextID)
	m.accounts[id] = &Account{ID: id, Handle: handle, GitHubID: github, Created: time.Now()}
	return id, nil
}

// CreateAccount makes an account with no way to sign in (tests, simulator).
func (m *Memory) CreateAccount(_ context.Context, handle string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.newAccountLocked(handle, 0)
}

// AccountByKey finds the account an SSH key belongs to.
func (m *Memory) AccountByKey(_ context.Context, fingerprint string) (id, handle string, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[fingerprint]
	if !ok || m.banned[k.account] {
		return "", "", false, nil
	}
	now := time.Now()
	k.LastUsed = &now
	return k.account, m.accounts[k.account].Handle, true, nil
}

// Claim creates an account with this callsign and binds the SSH key to it.
func (m *Memory) Claim(_ context.Context, handle, fingerprint, publicKey string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, linked := m.keys[fingerprint]; linked {
		return "", ErrKeyLinked
	}
	id, err := m.newAccountLocked(handle, 0)
	if err != nil {
		return "", err
	}
	m.keys[fingerprint] = &memKey{Key{Fingerprint: fingerprint, PublicKey: publicKey, Created: time.Now()}, id}
	return id, nil
}

// Account returns an account by id.
func (m *Memory) Account(_ context.Context, id string) (Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[id]
	if !ok {
		return Account{}, ErrNotFound
	}
	return *a, nil
}

// AccountByGitHub finds the account a GitHub user signs in to.
func (m *Memory) AccountByGitHub(_ context.Context, githubID int64) (id, handle string, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.GitHubID == githubID && !m.banned[a.ID] {
			return a.ID, a.Handle, true, nil
		}
	}
	return "", "", false, nil
}

// CreateGitHubAccount makes an account for a GitHub user.
func (m *Memory) CreateGitHubAccount(_ context.Context, handle string, githubID int64) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.newAccountLocked(handle, githubID)
}

// SetGitHub links a GitHub user to an account.
func (m *Memory) SetGitHub(_ context.Context, id string, githubID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.GitHubID == githubID && a.ID != id {
			return ErrGitHubLinked
		}
	}
	if a, ok := m.accounts[id]; ok {
		a.GitHubID = githubID
	}
	return nil
}

// Rename changes a callsign.
func (m *Memory) Rename(_ context.Context, id, handle string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts {
		if a.ID != id && strings.EqualFold(a.Handle, handle) {
			return auth.ErrCallsignTaken
		}
	}
	if a, ok := m.accounts[id]; ok {
		a.Handle = handle
	}
	return nil
}

// AddKey links an SSH key to an account.
func (m *Memory) AddKey(_ context.Context, id, fingerprint, publicKey, comment string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.keys[fingerprint]; ok {
		if k.account == id {
			return nil
		}
		return ErrKeyLinked
	}
	m.keys[fingerprint] = &memKey{Key{Fingerprint: fingerprint, PublicKey: publicKey, Comment: comment, Created: time.Now()}, id}
	return nil
}

func (m *Memory) keysLocked(id string) []Key {
	var out []Key
	for _, k := range m.keys {
		if k.account == id {
			out = append(out, k.Key)
		}
	}
	slices.SortFunc(out, func(a, b Key) int { return a.Created.Compare(b.Created) })
	return out
}

// Keys lists an account's SSH keys.
func (m *Memory) Keys(_ context.Context, id string) ([]Key, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.keysLocked(id), nil
}

// DeleteKey unlinks a key. The last way to sign in cannot be removed.
func (m *Memory) DeleteKey(_ context.Context, id, fingerprint string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[fingerprint]
	if !ok || k.account != id {
		return ErrNotFound
	}
	if len(m.keysLocked(id)) == 1 && m.accounts[id].GitHubID == 0 {
		return ErrLastSignIn
	}
	delete(m.keys, fingerprint)
	return nil
}

// CreateSession stores a signed-in browser by the hash of its token.
func (m *Memory) CreateSession(_ context.Context, hash []byte, id, userAgent string, expires time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.sessions[string(hash)] = &memSession{WebSession{ID: hex.EncodeToString(hash), Created: now, LastSeen: now, UserAgent: userAgent}, id, expires}
	return nil
}

// SessionAccount finds who a browser session belongs to.
func (m *Memory) SessionAccount(_ context.Context, hash []byte) (id, handle string, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[string(hash)]
	if !ok || time.Now().After(s.expires) || m.accounts[s.account] == nil || m.banned[s.account] {
		return "", "", false, nil
	}
	s.LastSeen = time.Now()
	return s.account, m.accounts[s.account].Handle, true, nil
}

func (m *Memory) sessionsLocked(id string) []WebSession {
	var out []WebSession
	for _, s := range m.sessions {
		if s.account == id && time.Now().Before(s.expires) {
			out = append(out, s.WebSession)
		}
	}
	slices.SortFunc(out, func(a, b WebSession) int { return b.LastSeen.Compare(a.LastSeen) })
	return out
}

// Sessions lists an account's signed-in browsers.
func (m *Memory) Sessions(_ context.Context, id string) ([]WebSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionsLocked(id), nil
}

// DeleteSession signs one browser out.
func (m *Memory) DeleteSession(_ context.Context, id, sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	hash, _ := hex.DecodeString(sessionID)
	s, ok := m.sessions[string(hash)]
	if !ok || s.account != id {
		return ErrNotFound
	}
	delete(m.sessions, string(hash))
	return nil
}

// DeleteSessions signs every browser out.
func (m *Memory) DeleteSessions(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for h, s := range m.sessions {
		if s.account == id {
			delete(m.sessions, h)
		}
	}
	return nil
}

// CreateLinkCode stores a fresh code.
func (m *Memory) CreateLinkCode(_ context.Context, c LinkCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.codes[c.Code]; taken {
		return fmt.Errorf("link code %s exists", c.Code)
	}
	m.codes[c.Code] = &memCode{LinkCode: c}
	return nil
}

func (m *Memory) liveCodeLocked(code, direction string) (*memCode, bool) {
	c, ok := m.codes[code]
	return c, ok && !c.used && c.Direction == direction && time.Now().Before(c.Expires)
}

// PeekLinkCode tells who a live code would sign in, without using it.
func (m *Memory) PeekLinkCode(_ context.Context, code, direction string) (account, handle string, ok bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.liveCodeLocked(code, direction)
	if !ok {
		return "", "", false, nil
	}
	if a := m.accounts[c.Account]; a != nil {
		handle = a.Handle
	}
	return c.Account, handle, true, nil
}

// ConsumeLinkCode uses a live code once.
func (m *Memory) ConsumeLinkCode(_ context.Context, code, direction string) (LinkCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.liveCodeLocked(code, direction)
	if !ok {
		return LinkCode{}, ErrNotFound
	}
	c.used = true
	return c.LinkCode, nil
}

// matchesOfLocked yields the created event of every match the account
// played, with its stored index.
func (m *Memory) matchesOfLocked(id string, f func(mid string, e *match.Event, seat int)) {
	for mid, evs := range m.events {
		var e match.Event
		if len(evs) == 0 || json.Unmarshal(evs[0], &e) != nil || e.Config == nil {
			continue
		}
		for p, seat := range e.Config.Seats {
			if seat.Player == id {
				f(mid, &e, p)
			}
		}
	}
}

// Export gathers everything stored about an account.
func (m *Memory) Export(_ context.Context, id string) (Export, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[id]
	if !ok {
		return Export{}, ErrNotFound
	}
	x := Export{Account: *a, Keys: m.keysLocked(id), Sessions: m.sessionsLocked(id)}
	m.matchesOfLocked(id, func(mid string, e *match.Event, seat int) {
		c := e.Config
		x.Matches = append(x.Matches, ExportMatch{
			ID: mid, Pool: c.Mode.String(), TC: c.TC.ID, Rated: c.Rated, Created: e.At, Seat: seat,
			Opponent: c.Seats[1-seat].Label, Result: "recorded",
		})
	})
	for _, pool := range []string{"classic", "salvo"} {
		if r, ok := m.ratings[id+"|"+pool]; ok {
			x.Ratings = append(x.Ratings, ExportRating{Pool: pool, Rating: r.R, RD: r.RD})
		}
	}
	return x, nil
}

// DeleteAccount removes an account and everything that names it.
func (m *Memory) DeleteAccount(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	live := false
	m.matchesOfLocked(id, func(mid string, _ *match.Event, _ int) { live = live || slices.Contains(m.live, mid) })
	if live {
		return ErrLiveMatch
	}
	m.matchesOfLocked(id, func(mid string, _ *match.Event, _ int) {
		if b, err := anonymize(m.events[mid][0], id); err == nil {
			m.events[mid][0] = b
		}
	})
	for fp, k := range m.keys {
		if k.account == id {
			delete(m.keys, fp)
		}
	}
	for h, s := range m.sessions {
		if s.account == id {
			delete(m.sessions, h)
		}
	}
	for c, l := range m.codes {
		if l.Account == id {
			delete(m.codes, c)
		}
	}
	for k := range m.ratings {
		if strings.HasPrefix(k, id+"|") {
			delete(m.ratings, k)
		}
	}
	delete(m.accounts, id)
	return nil
}
