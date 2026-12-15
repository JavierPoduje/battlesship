package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/match"
	"github.com/JavierPoduje/battlesship/internal/store/db"
)

// Identity errors.
var (
	ErrNotFound      = errors.New("not found")
	ErrGitHubLinked  = errors.New("that GitHub account is linked to another callsign")
	ErrLiveMatch     = errors.New("finish or resign your live match first")
	ErrLastSignIn    = errors.New("that is your only way to sign in: add a key or link GitHub first")
	DeletedCaptain   = "deleted captain"
	deletedPlayerRef = "deleted"
)

// Account is a player with a callsign.
type Account struct {
	ID       string    `json:"id"`
	Handle   string    `json:"handle"`
	GitHubID int64     `json:"githubId,omitempty"`
	Created  time.Time `json:"created"`
}

// Key is an SSH key that signs in to an account.
type Key struct {
	Fingerprint string     `json:"fingerprint"`
	PublicKey   string     `json:"publicKey"`
	Comment     string     `json:"comment"`
	Created     time.Time  `json:"created"`
	LastUsed    *time.Time `json:"lastUsed,omitempty"`
}

// WebSession is a signed-in browser. ID is the hex of the token's hash, so
// it can name a session without revealing it.
type WebSession struct {
	ID        string    `json:"id"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen"`
	UserAgent string    `json:"userAgent"`
}

// Link code directions.
const (
	WebToSSH = "web_to_ssh"
	SSHToWeb = "ssh_to_web"
)

// LinkCode is a single-use, short-lived code joining a browser and a
// terminal. Account is set when the side that made it was signed in;
// SessionHash names the browser waiting on it.
type LinkCode struct {
	Code        string
	Direction   string
	Account     string
	SessionHash []byte
	Expires     time.Time
}

// ExportMatch is one game in an account export.
type ExportMatch struct {
	ID       string     `json:"id"`
	Pool     string     `json:"pool"`
	TC       string     `json:"timeControl"`
	Rated    bool       `json:"rated"`
	Created  time.Time  `json:"created"`
	Ended    *time.Time `json:"ended,omitempty"`
	Seat     int        `json:"seat"`
	Opponent string     `json:"opponent"`
	Result   string     `json:"result"`
	Delta    int        `json:"ratingDelta"`
}

// ExportRating is one pool's rating in an export.
type ExportRating struct {
	Pool   string  `json:"pool"`
	Rating float64 `json:"rating"`
	RD     float64 `json:"rd"`
	Games  int     `json:"games"`
	Wins   int     `json:"wins"`
	Losses int     `json:"losses"`
}

// Export is everything stored about an account.
type Export struct {
	Account  Account        `json:"account"`
	Keys     []Key          `json:"sshKeys"`
	Sessions []WebSession   `json:"webSessions"`
	Ratings  []ExportRating `json:"ratings"`
	Matches  []ExportMatch  `json:"matches"`
}

func uid(id string) pgtype.UUID {
	var u pgtype.UUID
	_ = u.Scan(id)
	return u
}

func when(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// Account returns an account by id.
func (s *Postgres) Account(ctx context.Context, id string) (Account, error) {
	r, err := s.q.GetAccount(ctx, uid(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	return Account{ID: r.ID.String(), Handle: r.Handle, GitHubID: r.GithubID.Int64, Created: r.CreatedAt.Time}, nil
}

// AccountByGitHub finds the account a GitHub user signs in to.
func (s *Postgres) AccountByGitHub(ctx context.Context, githubID int64) (id, handle string, ok bool, err error) {
	r, err := s.q.AccountByGitHub(ctx, pgtype.Int8{Int64: githubID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return r.ID.String(), r.Handle, true, nil
}

// CreateGitHubAccount makes an account for a GitHub user.
func (s *Postgres) CreateGitHubAccount(ctx context.Context, handle string, githubID int64) (string, error) {
	id, err := s.q.CreateGitHubAccount(ctx, db.CreateGitHubAccountParams{Handle: handle, GithubID: pgtype.Int8{Int64: githubID, Valid: true}})
	if isUnique(err) {
		if _, _, linked, _ := s.AccountByGitHub(ctx, githubID); linked {
			return "", ErrGitHubLinked
		}
		return "", auth.ErrCallsignTaken
	}
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// SetGitHub links a GitHub user to an account.
func (s *Postgres) SetGitHub(ctx context.Context, id string, githubID int64) error {
	err := s.q.SetGitHub(ctx, db.SetGitHubParams{ID: uid(id), GithubID: pgtype.Int8{Int64: githubID, Valid: true}})
	if isUnique(err) {
		return ErrGitHubLinked
	}
	return err
}

// Rename changes a callsign.
func (s *Postgres) Rename(ctx context.Context, id, handle string) error {
	err := s.q.Rename(ctx, db.RenameParams{ID: uid(id), Handle: handle})
	if isUnique(err) {
		return auth.ErrCallsignTaken
	}
	s.dropLeaderboards()
	return err
}

// AddKey links an SSH key to an account. Linking a key it already has is a
// no-op; a key of another account is refused.
func (s *Postgres) AddKey(ctx context.Context, id, fingerprint, publicKey, comment string) error {
	owner, err := s.q.KeyOwner(ctx, fingerprint)
	switch {
	case err == nil && owner.String() == id:
		return nil
	case err == nil:
		return ErrKeyLinked
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	err = s.q.InsertKeyComment(ctx, db.InsertKeyCommentParams{Fingerprint: fingerprint, AccountID: uid(id), PublicKey: publicKey, Comment: comment})
	if isUnique(err) {
		return ErrKeyLinked
	}
	return err
}

// Keys lists an account's SSH keys.
func (s *Postgres) Keys(ctx context.Context, id string) ([]Key, error) {
	rows, err := s.q.Keys(ctx, uid(id))
	if err != nil {
		return nil, err
	}
	out := make([]Key, 0, len(rows))
	for _, r := range rows {
		out = append(out, Key{Fingerprint: r.Fingerprint, PublicKey: r.PublicKey, Comment: r.Comment, Created: r.CreatedAt.Time, LastUsed: when(r.LastUsedAt)})
	}
	return out, nil
}

// DeleteKey unlinks a key. The last way to sign in cannot be removed.
func (s *Postgres) DeleteKey(ctx context.Context, id, fingerprint string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		keys, err := q.Keys(ctx, uid(id))
		if err != nil {
			return err
		}
		acct, err := q.GetAccount(ctx, uid(id))
		if err != nil {
			return err
		}
		if len(keys) == 1 && !acct.GithubID.Valid && keys[0].Fingerprint == fingerprint {
			return ErrLastSignIn
		}
		n, err := q.DeleteKey(ctx, db.DeleteKeyParams{AccountID: uid(id), Fingerprint: fingerprint})
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}

// CreateSession stores a signed-in browser by the hash of its token.
func (s *Postgres) CreateSession(ctx context.Context, hash []byte, id, userAgent string, expires time.Time) error {
	return s.q.InsertSession(ctx, db.InsertSessionParams{IDHash: hash, AccountID: uid(id), ExpiresAt: ts(expires), UserAgent: userAgent})
}

// SessionAccount finds who a browser session belongs to.
func (s *Postgres) SessionAccount(ctx context.Context, hash []byte) (id, handle string, ok bool, err error) {
	r, err := s.q.SessionAccount(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return r.ID.String(), r.Handle, true, nil
}

// Sessions lists an account's signed-in browsers.
func (s *Postgres) Sessions(ctx context.Context, id string) ([]WebSession, error) {
	rows, err := s.q.Sessions(ctx, uid(id))
	if err != nil {
		return nil, err
	}
	out := make([]WebSession, 0, len(rows))
	for _, r := range rows {
		out = append(out, WebSession{ID: hex.EncodeToString(r.IDHash), Created: r.CreatedAt.Time, LastSeen: r.LastSeenAt.Time, UserAgent: r.UserAgent})
	}
	return out, nil
}

// DeleteSession signs one browser out.
func (s *Postgres) DeleteSession(ctx context.Context, id, sessionID string) error {
	hash, err := hex.DecodeString(sessionID)
	if err != nil {
		return ErrNotFound
	}
	n, err := s.q.DeleteSession(ctx, db.DeleteSessionParams{AccountID: uid(id), IDHash: hash})
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// DeleteSessions signs every browser out.
func (s *Postgres) DeleteSessions(ctx context.Context, id string) error {
	return s.q.DeleteSessions(ctx, uid(id))
}

// CreateLinkCode stores a fresh code.
func (s *Postgres) CreateLinkCode(ctx context.Context, c LinkCode) error {
	var acct pgtype.UUID
	if c.Account != "" {
		acct = uid(c.Account)
	}
	return s.q.InsertLinkCode(ctx, db.InsertLinkCodeParams{Code: c.Code, Direction: c.Direction, AccountID: acct, WebSessionHash: c.SessionHash, ExpiresAt: ts(c.Expires)})
}

// PeekLinkCode tells who a live code would sign in, without using it.
func (s *Postgres) PeekLinkCode(ctx context.Context, code, direction string) (account, handle string, ok bool, err error) {
	r, err := s.q.PeekLinkCode(ctx, db.PeekLinkCodeParams{Code: code, Direction: direction})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if r.AccountID.Valid {
		account = r.AccountID.String()
	}
	return account, r.Handle.String, true, nil
}

// ConsumeLinkCode uses a live code once.
func (s *Postgres) ConsumeLinkCode(ctx context.Context, code, direction string) (LinkCode, error) {
	r, err := s.q.ConsumeLinkCode(ctx, db.ConsumeLinkCodeParams{Code: code, Direction: direction})
	if errors.Is(err, pgx.ErrNoRows) {
		return LinkCode{}, ErrNotFound
	}
	if err != nil {
		return LinkCode{}, err
	}
	c := LinkCode{Code: code, Direction: direction, SessionHash: r.WebSessionHash}
	if r.AccountID.Valid {
		c.Account = r.AccountID.String()
	}
	return c, nil
}

// Export gathers everything stored about an account.
func (s *Postgres) Export(ctx context.Context, id string) (Export, error) {
	var x Export
	var err error
	if x.Account, err = s.Account(ctx, id); err != nil {
		return x, err
	}
	if x.Keys, err = s.Keys(ctx, id); err != nil {
		return x, err
	}
	if x.Sessions, err = s.Sessions(ctx, id); err != nil {
		return x, err
	}
	rs, err := s.q.AccountRatings(ctx, uid(id))
	if err != nil {
		return x, err
	}
	for _, r := range rs {
		x.Ratings = append(x.Ratings, ExportRating{Pool: r.Pool, Rating: r.Rating, RD: r.Rd, Games: int(r.Games), Wins: int(r.Wins), Losses: int(r.Losses)})
	}
	ms, err := s.q.AccountMatches(ctx, uid(id))
	if err != nil {
		return x, err
	}
	for _, m := range ms {
		seat, opp, delta := 0, m.P2Label, m.P1RatingDelta.Int32
		if m.P2Account.String() == id {
			seat, opp, delta = 1, m.P1Label, m.P2RatingDelta.Int32
		}
		x.Matches = append(x.Matches, ExportMatch{
			ID: m.ID, Pool: m.Pool, TC: m.TimeControl, Rated: m.Rated, Created: m.CreatedAt.Time, Ended: when(m.EndedAt),
			Seat: seat, Opponent: opp, Result: outcome(m.Winner, seat, m.EndReason.String), Delta: int(delta),
		})
	}
	return x, nil
}

func outcome(winner pgtype.Int2, seat int, reason string) string {
	switch {
	case !winner.Valid && reason == "":
		return "live"
	case !winner.Valid:
		return "aborted"
	case int(winner.Int16) == seat+1:
		return "won"
	}
	return "lost"
}

// DeleteAccount removes an account and everything that names it. Its games
// stay, played by a "deleted captain".
func (s *Postgres) DeleteAccount(ctx context.Context, id string) error {
	defer s.dropLeaderboards()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		live, err := q.LiveMatchesOf(ctx, uid(id))
		if err != nil {
			return err
		}
		if live > 0 {
			return ErrLiveMatch
		}
		evs, err := q.CreatedEvents(ctx, uid(id))
		if err != nil {
			return err
		}
		for _, e := range evs {
			b, err := anonymize(e.Payload, id)
			if err != nil {
				return err
			}
			if err := q.SetEventPayload(ctx, db.SetEventPayloadParams{MatchID: e.MatchID, Seq: e.Seq, Payload: b}); err != nil {
				return err
			}
		}
		if err := q.AnonymizeP1(ctx, uid(id)); err != nil {
			return err
		}
		if err := q.AnonymizeP2(ctx, uid(id)); err != nil {
			return err
		}
		return q.DeleteAccount(ctx, uid(id)) // cascades keys, sessions, codes, ratings, history
	})
}

// anonymize rewrites a stored created event so the seat no longer names
// the account.
func anonymize(payload []byte, id string) ([]byte, error) {
	var e match.Event
	if err := json.Unmarshal(payload, &e); err != nil {
		return nil, err
	}
	if e.Config != nil {
		for p := range e.Config.Seats {
			if e.Config.Seats[p].Player == id {
				e.Config.Seats[p].Player = deletedPlayerRef + ":" + id[:8]
				e.Config.Seats[p].Label = DeletedCaptain
			}
		}
	}
	return json.Marshal(e)
}
