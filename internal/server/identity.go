package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/proto"
	"github.com/JavierPoduje/battlesship/internal/store"
)

// Accounts is what the web needs from the store.
type Accounts interface {
	Account(ctx context.Context, id string) (store.Account, error)
	AccountByGitHub(ctx context.Context, githubID int64) (id, handle string, ok bool, err error)
	CreateGitHubAccount(ctx context.Context, handle string, githubID int64) (string, error)
	SetGitHub(ctx context.Context, id string, githubID int64) error
	Rename(ctx context.Context, id, handle string) error
	AddKey(ctx context.Context, id, fingerprint, publicKey, comment string) error
	Keys(ctx context.Context, id string) ([]store.Key, error)
	DeleteKey(ctx context.Context, id, fingerprint string) error
	CreateSession(ctx context.Context, hash []byte, id, userAgent string, expires time.Time) error
	SessionAccount(ctx context.Context, hash []byte) (id, handle string, ok bool, err error)
	Sessions(ctx context.Context, id string) ([]store.WebSession, error)
	DeleteSession(ctx context.Context, id, sessionID string) error
	DeleteSessions(ctx context.Context, id string) error
	CreateLinkCode(ctx context.Context, c store.LinkCode) error
	PeekLinkCode(ctx context.Context, code, direction string) (account, handle string, ok bool, err error)
	ConsumeLinkCode(ctx context.Context, code, direction string) (store.LinkCode, error)
	Export(ctx context.Context, id string) (store.Export, error)
	DeleteAccount(ctx context.Context, id string) error
}

// GitHub configures sign-in with GitHub. Empty ClientID turns it off.
type GitHub struct {
	ClientID, ClientSecret string
	// Endpoints, overridable for tests.
	AuthURL, TokenURL, APIURL, KeysURL string
}

const (
	sessionCookie = "bs_session"
	oauthCookie   = "bs_oauth"
	sessionTTL    = auth.SessionTTL
	linkTTL       = auth.LinkTTL
)

func token() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is how a session token is stored: only its hash is kept.
func HashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// identity resolves a request to an account session or nothing.
type identity struct {
	hash   []byte
	id     string
	handle string
}

func (s *web) who(r *http.Request) (identity, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) < 32 || s.accounts == nil {
		return identity{}, false
	}
	h := HashToken(c.Value)
	id, handle, ok, err := s.accounts.SessionAccount(r.Context(), h)
	if err != nil || !ok {
		return identity{hash: h}, false
	}
	return identity{hash: h, id: id, handle: handle}, true
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func setSession(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode,
	})
}

// web holds the identity endpoints' dependencies.
type web struct {
	accounts Accounts
	github   GitHub
	public   string // https://battlesship.com
	log      interface{ Error(string, ...any) }
	client   *http.Client

	mu     sync.Mutex
	offers map[string]keyOffer // session hash → GitHub keys offered after sign-in
}

// keyOffer is the "link these keys?" offer after a GitHub sign-in.
// shortcut: kept in memory (one machine); a restart drops pending offers,
// which the account page can re-request by signing in with GitHub again.
type keyOffer struct {
	keys    []string // authorized_keys lines
	expires time.Time
}

type apiError struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) { writeJSON(w, status, apiError{msg}) }

// csrf guards state-changing calls: a same-origin Origin (when sent) and a
// custom header, which a cross-site form or a simple request cannot set.
func csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-Battlesship") != "1" {
				fail(w, http.StatusForbidden, "missing X-Battlesship header")
				return
			}
			if o := r.Header.Get("Origin"); o != "" {
				if u, err := url.Parse(o); err != nil || u.Host != r.Host {
					fail(w, http.StatusForbidden, "cross-origin request")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *web) routes(mux *http.ServeMux) {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/me", s.me)
	api.HandleFunc("POST /api/v1/link/terminal", s.linkTerminal)
	api.HandleFunc("GET /api/v1/link/{code}", s.peekLink)
	api.HandleFunc("POST /api/v1/link/{code}", s.useLink)
	api.HandleFunc("GET /api/v1/account", s.signedIn(s.account))
	api.HandleFunc("POST /api/v1/rename", s.signedIn(s.rename))
	api.HandleFunc("POST /api/v1/keys/delete", s.signedIn(s.deleteKey))
	api.HandleFunc("POST /api/v1/sessions/revoke", s.signedIn(s.revoke))
	api.HandleFunc("POST /api/v1/sessions/revoke-all", s.signedIn(s.revokeAll))
	api.HandleFunc("POST /api/v1/signout", s.signOut)
	api.HandleFunc("GET /api/v1/export", s.signedIn(s.export))
	api.HandleFunc("POST /api/v1/delete", s.signedIn(s.deleteAccount))
	api.HandleFunc("GET /api/v1/github/keys", s.signedIn(s.githubOffer))
	api.HandleFunc("POST /api/v1/github/keys", s.signedIn(s.githubLink))
	mux.Handle("GET /api/", csrf(api))
	mux.Handle("POST /api/", csrf(api))
	mux.HandleFunc("GET /auth/github", s.githubStart)
	mux.HandleFunc("GET /auth/github/callback", s.githubCallback)
}

func (s *web) signedIn(h func(http.ResponseWriter, *http.Request, identity)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		who, ok := s.who(r)
		if !ok {
			fail(w, http.StatusUnauthorized, "sign in first")
			return
		}
		h(w, r, who)
	}
}

type meResponse struct {
	Account *store.Account `json:"account,omitempty"`
	GitHub  bool           `json:"github"`
}

func (s *web) me(w http.ResponseWriter, r *http.Request) {
	out := meResponse{GitHub: s.github.ClientID != ""}
	if who, ok := s.who(r); ok {
		if a, err := s.accounts.Account(r.Context(), who.id); err == nil {
			out.Account = &a
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// linkTerminal starts "sign in with your terminal": the browser shows
// `ssh battlesship.com login CODE`. A signed-in browser uses the same flow
// to add a key from another machine.
func (s *web) linkTerminal(w http.ResponseWriter, r *http.Request) {
	c := store.LinkCode{Code: auth.NewLinkCode(), Direction: store.WebToSSH, Expires: time.Now().Add(linkTTL)}
	if who, ok := s.who(r); ok {
		c.Account, c.SessionHash = who.id, who.hash
	} else {
		t := token()
		c.SessionHash = HashToken(t)
		setSession(w, r, t, int(sessionTTL/time.Second)) // becomes a session once the terminal says so
	}
	if err := s.accounts.CreateLinkCode(r.Context(), c); err != nil {
		s.log.Error("link code", "err", err)
		fail(w, http.StatusInternalServerError, "could not make a code")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": c.Code, "expires": c.Expires})
}

func (s *web) peekLink(w http.ResponseWriter, r *http.Request) {
	_, handle, ok, err := s.accounts.PeekLinkCode(r.Context(), auth.NormalizeLinkCode(r.PathValue("code")), store.SSHToWeb)
	if err != nil || !ok {
		fail(w, http.StatusNotFound, "that code has expired or was already used")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"handle": handle})
}

// useLink is "open in browser": a code the terminal made signs this browser in.
func (s *web) useLink(w http.ResponseWriter, r *http.Request) {
	c, err := s.accounts.ConsumeLinkCode(r.Context(), auth.NormalizeLinkCode(r.PathValue("code")), store.SSHToWeb)
	if err != nil {
		fail(w, http.StatusNotFound, "that code has expired or was already used")
		return
	}
	s.startSession(w, r, c.Account)
}

func (s *web) startSession(w http.ResponseWriter, r *http.Request, account string) bool {
	t := token()
	if err := s.accounts.CreateSession(r.Context(), HashToken(t), account, userAgent(r), time.Now().Add(sessionTTL)); err != nil {
		s.log.Error("create session", "err", err)
		fail(w, http.StatusInternalServerError, "could not sign in")
		return false
	}
	setSession(w, r, t, int(sessionTTL/time.Second))
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
	return true
}

// userAgent is a short, display-only summary of the browser.
func userAgent(r *http.Request) string {
	ua := r.UserAgent()
	for _, b := range []string{"Firefox", "Edg", "Chrome", "Safari"} {
		if strings.Contains(ua, b) {
			os := "unknown OS"
			for _, o := range []string{"Android", "iPhone", "iPad", "Mac OS", "Windows", "Linux"} {
				if strings.Contains(ua, o) {
					os = o
					break
				}
			}
			return strings.Replace(b, "Edg", "Edge", 1) + " on " + os
		}
	}
	return "a browser"
}

type accountResponse struct {
	Account  store.Account      `json:"account"`
	Keys     []store.Key        `json:"keys"`
	Sessions []store.WebSession `json:"sessions"`
	Current  string             `json:"current"`
	GitHub   bool               `json:"github"`
}

func (s *web) account(w http.ResponseWriter, r *http.Request, who identity) {
	ctx := r.Context()
	a, err := s.accounts.Account(ctx, who.id)
	keys, err2 := s.accounts.Keys(ctx, who.id)
	sess, err3 := s.accounts.Sessions(ctx, who.id)
	if err := errors.Join(err, err2, err3); err != nil {
		s.log.Error("account", "err", err)
		fail(w, http.StatusInternalServerError, "could not load your account")
		return
	}
	if keys == nil { // JSON [] rather than null: the page maps over both
		keys = []store.Key{}
	}
	if sess == nil {
		sess = []store.WebSession{}
	}
	writeJSON(w, http.StatusOK, accountResponse{a, keys, sess, hex.EncodeToString(who.hash), s.github.ClientID != ""})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10)).Decode(v)
}

// result maps a store error to a response.
func (s *web) result(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, auth.ErrCallsignShape), errors.Is(err, auth.ErrCallsignReserved), errors.Is(err, auth.ErrCallsignTaken),
		errors.Is(err, store.ErrLastSignIn), errors.Is(err, store.ErrLiveMatch), errors.Is(err, store.ErrKeyLinked):
		fail(w, http.StatusConflict, err.Error())
	default:
		s.log.Error("account change", "err", err)
		fail(w, http.StatusInternalServerError, "something went wrong")
	}
}

func (s *web) rename(w http.ResponseWriter, r *http.Request, who identity) {
	var in struct{ Handle string }
	if readJSON(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	h := auth.NormalizeCallsign(in.Handle)
	if err := auth.ValidateCallsign(h); err != nil {
		s.result(w, err)
		return
	}
	s.result(w, s.accounts.Rename(r.Context(), who.id, h))
}

func (s *web) deleteKey(w http.ResponseWriter, r *http.Request, who identity) {
	var in struct{ Fingerprint string }
	if readJSON(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	s.result(w, s.accounts.DeleteKey(r.Context(), who.id, in.Fingerprint))
}

func (s *web) revoke(w http.ResponseWriter, r *http.Request, who identity) {
	var in struct{ ID string }
	if readJSON(r, &in) != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	s.result(w, s.accounts.DeleteSession(r.Context(), who.id, in.ID))
}

func (s *web) revokeAll(w http.ResponseWriter, r *http.Request, who identity) {
	setSession(w, r, "", -1)
	s.result(w, s.accounts.DeleteSessions(r.Context(), who.id))
}

func (s *web) signOut(w http.ResponseWriter, r *http.Request) {
	if who, ok := s.who(r); ok {
		_ = s.accounts.DeleteSession(r.Context(), who.id, hex.EncodeToString(who.hash))
	}
	setSession(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *web) export(w http.ResponseWriter, r *http.Request, who identity) {
	x, err := s.accounts.Export(r.Context(), who.id)
	if err != nil {
		s.result(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="battlesship-`+x.Account.Handle+`.json"`)
	writeJSON(w, http.StatusOK, x)
}

// deleteAccount needs the callsign typed back, so it is never one click.
func (s *web) deleteAccount(w http.ResponseWriter, r *http.Request, who identity) {
	var in struct{ Confirm string }
	if readJSON(r, &in) != nil || !strings.EqualFold(in.Confirm, who.handle) {
		fail(w, http.StatusBadRequest, "type your callsign to confirm")
		return
	}
	if err := s.accounts.DeleteAccount(r.Context(), who.id); err != nil {
		s.result(w, err)
		return
	}
	setSession(w, r, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// wsIdentity is who a WebSocket plays as: the signed-in account, or a guest.
func (s *web) wsIdentity(w http.ResponseWriter, r *http.Request) proto.Identity {
	if who, ok := s.who(r); ok {
		return proto.Identity{ID: who.id, Label: who.handle}
	}
	return webGuest(w, r)
}

// fingerprintOf reads an authorized_keys line.
func fingerprintOf(line string) (fp, comment string, ok bool) {
	k, c, _, _, err := gossh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return "", "", false
	}
	return gossh.FingerprintSHA256(k), c, true
}
