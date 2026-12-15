package server

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/store"
)

func (g GitHub) withDefaults() GitHub {
	if g.AuthURL == "" {
		g.AuthURL = "https://github.com/login/oauth/authorize"
	}
	if g.TokenURL == "" {
		g.TokenURL = "https://github.com/login/oauth/access_token"
	}
	if g.APIURL == "" {
		g.APIURL = "https://api.github.com"
	}
	if g.KeysURL == "" {
		g.KeysURL = "https://github.com"
	}
	return g
}

func (s *web) callbackURL() string { return s.public + "/auth/github/callback" }

// githubStart redirects to GitHub with a fresh state and a PKCE challenge,
// both remembered in a short-lived cookie.
func (s *web) githubStart(w http.ResponseWriter, r *http.Request) {
	if s.github.ClientID == "" {
		http.Error(w, "GitHub sign-in is not configured", http.StatusNotFound)
		return
	}
	state, verifier := token(), token()
	http.SetCookie(w, &http.Cookie{
		Name: oauthCookie, Value: state + "." + verifier, Path: "/auth/github", MaxAge: 600,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode,
	})
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id": {s.github.ClientID}, "redirect_uri": {s.callbackURL()}, "scope": {""},
		"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"allow_signup": {"true"},
	}
	http.Redirect(w, r, s.github.AuthURL+"?"+q.Encode(), http.StatusFound)
}

type githubUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

func (s *web) githubCallback(w http.ResponseWriter, r *http.Request) {
	ck, err := r.Cookie(oauthCookie)
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Path: "/auth/github", MaxAge: -1})
	state, verifier, _ := strings.Cut(func() string {
		if err != nil {
			return ""
		}
		return ck.Value
	}(), ".")
	if state == "" || r.URL.Query().Get("state") != state {
		http.Redirect(w, r, "/signin?error=state", http.StatusFound)
		return
	}
	user, err := s.githubUser(r, r.URL.Query().Get("code"), verifier)
	if err != nil {
		s.log.Error("github sign-in", "err", err)
		http.Redirect(w, r, "/signin?error=github", http.StatusFound)
		return
	}
	ctx := r.Context()
	if who, ok := s.who(r); ok { // signed in already: link GitHub to this account
		if err := s.accounts.SetGitHub(ctx, who.id, user.ID); err != nil {
			http.Redirect(w, r, "/account?error=github-linked", http.StatusFound)
			return
		}
		s.offerKeys(who.hash, user.Login)
		http.Redirect(w, r, "/account?keys=offer", http.StatusFound)
		return
	}
	id, _, ok, err := s.accounts.AccountByGitHub(ctx, user.ID)
	if err == nil && !ok {
		id, err = s.createGitHubAccount(r, user)
	}
	if err != nil {
		s.log.Error("github account", "err", err)
		http.Redirect(w, r, "/signin?error=account", http.StatusFound)
		return
	}
	t := token()
	if err := s.accounts.CreateSession(ctx, HashToken(t), id, userAgent(r), time.Now().Add(sessionTTL)); err != nil {
		s.log.Error("create session", "err", err)
		http.Redirect(w, r, "/signin?error=session", http.StatusFound)
		return
	}
	setSession(w, r, t, int(sessionTTL/time.Second))
	s.offerKeys(HashToken(t), user.Login)
	http.Redirect(w, r, "/account?keys=offer", http.StatusFound)
}

// createGitHubAccount uses the GitHub login as the callsign when it is a
// valid, free one, else a numbered "captain".
func (s *web) createGitHubAccount(r *http.Request, user githubUser) (string, error) {
	tries := []string{auth.NormalizeCallsign(user.Login)}
	for i := range 5 {
		tries = append(tries, fmt.Sprintf("captain-%d", (user.ID+int64(i)*7919)%100000))
	}
	for _, h := range tries {
		if auth.ValidateCallsign(h) != nil {
			continue
		}
		id, err := s.accounts.CreateGitHubAccount(r.Context(), h, user.ID)
		if errors.Is(err, auth.ErrCallsignTaken) {
			continue
		}
		return id, err
	}
	return "", errors.New("no free callsign for this GitHub user")
}

func (s *web) githubUser(r *http.Request, code, verifier string) (githubUser, error) {
	var u githubUser
	form := url.Values{
		"client_id": {s.github.ClientID}, "client_secret": {s.github.ClientSecret},
		"code": {code}, "redirect_uri": {s.callbackURL()}, "code_verifier": {verifier},
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, s.github.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := s.getJSON(req, &tok); err != nil {
		return u, err
	}
	if tok.AccessToken == "" {
		return u, fmt.Errorf("token exchange: %s", tok.Error)
	}
	req, _ = http.NewRequestWithContext(r.Context(), http.MethodGet, s.github.APIURL+"/user", nil)
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	if err := s.getJSON(req, &u); err != nil {
		return u, err
	}
	if u.ID == 0 || u.Login == "" {
		return u, errors.New("github returned no user")
	}
	return u, nil
}

func (s *web) getJSON(req *http.Request, v any) error {
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", req.URL.Path, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// offerKeys fetches the GitHub user's public SSH keys, so the account page
// can offer to link the ones not linked yet. Failure only skips the offer.
func (s *web) offerKeys(session []byte, login string) {
	req, err := http.NewRequest(http.MethodGet, s.github.KeysURL+"/"+url.PathEscape(login)+".keys", nil)
	if err != nil {
		return
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return
	}
	var keys []string
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 64<<10))
	for sc.Scan() && len(keys) < 20 {
		if _, _, ok := fingerprintOf(sc.Text()); ok {
			keys = append(keys, strings.TrimSpace(sc.Text()))
		}
	}
	if len(keys) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, o := range s.offers {
		if time.Now().After(o.expires) {
			delete(s.offers, k)
		}
	}
	s.offers[string(session)] = keyOffer{keys: keys, expires: time.Now().Add(10 * time.Minute)}
}

type offeredKey struct {
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Linked      bool   `json:"linked"`
}

func (s *web) pendingOffer(session []byte) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.offers[string(session)]
	if !ok || time.Now().After(o.expires) {
		return nil
	}
	return o.keys
}

func (s *web) githubOffer(w http.ResponseWriter, r *http.Request, who identity) {
	mine, _ := s.accounts.Keys(r.Context(), who.id)
	linked := map[string]bool{}
	for _, k := range mine {
		linked[k.Fingerprint] = true
	}
	out := []offeredKey{}
	for _, line := range s.pendingOffer(who.hash) {
		fp, _, _ := fingerprintOf(line)
		out = append(out, offeredKey{Fingerprint: fp, Type: strings.Fields(line)[0], Linked: linked[fp]})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *web) githubLink(w http.ResponseWriter, r *http.Request, who identity) {
	added := 0
	for _, line := range s.pendingOffer(who.hash) {
		fp, _, _ := fingerprintOf(line)
		err := s.accounts.AddKey(r.Context(), who.id, fp, line, "from GitHub")
		if err == nil {
			added++
		} else if !errors.Is(err, store.ErrKeyLinked) {
			s.result(w, err)
			return
		}
	}
	s.mu.Lock()
	delete(s.offers, string(who.hash))
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]int{"added": added})
}
