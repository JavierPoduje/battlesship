package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/JavierPoduje/battlesship/internal/auth"
	"github.com/JavierPoduje/battlesship/internal/store"
)

type client struct {
	t   *testing.T
	c   *http.Client
	url string
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, base}
}

// call does a request and decodes JSON into out; it returns the status.
func (c *client) call(method, path string, body any, out any) int {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, c.url+path, r)
	if method == http.MethodPost {
		req.Header.Set("X-Battlesship", "1")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func pubKey(t *testing.T) (line, fp string) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, err := gossh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(gossh.MarshalAuthorizedKey(k))), gossh.FingerprintSHA256(k)
}

func TestIdentityOverHTTP(t *testing.T) {
	old := tightRate
	tightRate = looseRate // every request here comes from one test IP
	t.Cleanup(func() { tightRate = old })
	ctx := context.Background()
	st := store.NewMemory()
	keyLine, keyFP := pubKey(t)

	// A fake GitHub: authorize redirects straight back, the token exchange
	// checks PKCE, /user and /<login>.keys answer for "Octo-Cat".
	var challenge, srvURL string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			challenge = r.URL.Query().Get("code_challenge")
			http.Redirect(w, r, r.URL.Query().Get("redirect_uri")+"?code=c0de&state="+url.QueryEscape(r.URL.Query().Get("state")), http.StatusFound)
		case "/token":
			_ = r.ParseForm()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "c0de" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				_, _ = w.Write([]byte(`{"error":"bad_verification_code"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"tok"}`))
		case "/user":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"id":4242,"login":"Octo-Cat"}`))
		case "/Octo-Cat.keys":
			_, _ = w.Write([]byte(keyLine + "\nnot a key\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()

	srv := httptest.NewServer(nil)
	defer srv.Close()
	srvURL = srv.URL
	srv.Config.Handler = New(Config{
		Static: fstest.MapFS{}, Logger: slog.New(slog.DiscardHandler), Accounts: st, PublicURL: srvURL,
		GitHub: GitHub{ClientID: "id", ClientSecret: "secret", AuthURL: gh.URL + "/authorize", TokenURL: gh.URL + "/token", APIURL: gh.URL, KeysURL: gh.URL},
	}).Handler()

	b := newClient(t, srvURL)

	t.Run("csrf", func(t *testing.T) {
		resp, _ := http.Post(srvURL+"/api/v1/signout", "application/json", nil)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("POST without the header: %d", resp.StatusCode)
		}
		req, _ := http.NewRequest(http.MethodPost, srvURL+"/api/v1/signout", nil)
		req.Header.Set("X-Battlesship", "1")
		req.Header.Set("Origin", "https://evil.example")
		resp, _ = http.DefaultClient.Do(req)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-origin POST: %d", resp.StatusCode)
		}
	})

	t.Run("web to terminal", func(t *testing.T) {
		var me meResponse
		b.call("GET", "/api/v1/me", nil, &me)
		if me.Account != nil || !me.GitHub {
			t.Fatalf("guest me %+v", me)
		}
		var link struct{ Code string }
		b.call("POST", "/api/v1/link/terminal", struct{}{}, &link)
		if auth.NormalizeLinkCode(link.Code) != link.Code {
			t.Fatalf("code %q", link.Code)
		}
		// What `ssh … login CODE` does for a key with a callsign.
		id, err := st.Claim(ctx, "kestrel", "SHA256:term", "k")
		if err != nil {
			t.Fatal(err)
		}
		c, err := st.ConsumeLinkCode(ctx, link.Code, store.WebToSSH)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.CreateSession(ctx, c.SessionHash, id, "terminal", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		b.call("GET", "/api/v1/me", nil, &me)
		if me.Account == nil || me.Account.Handle != "kestrel" {
			t.Fatalf("browser not signed in: %+v", me)
		}
	})

	t.Run("account page", func(t *testing.T) {
		if s := b.call("POST", "/api/v1/rename", map[string]string{"handle": "Admin"}, nil); s != http.StatusConflict {
			t.Fatalf("reserved rename: %d", s)
		}
		if s := b.call("POST", "/api/v1/rename", map[string]string{"handle": "Kestrel2"}, nil); s != http.StatusOK {
			t.Fatalf("rename: %d", s)
		}
		var page accountResponse
		b.call("GET", "/api/v1/account", nil, &page)
		if page.Account.Handle != "kestrel2" || len(page.Keys) != 1 || len(page.Sessions) != 1 || page.Sessions[0].ID != page.Current {
			t.Fatalf("account %+v", page)
		}
		if s := b.call("POST", "/api/v1/keys/delete", map[string]string{"fingerprint": "SHA256:term"}, nil); s != http.StatusConflict {
			t.Fatalf("removed the only key: %d", s)
		}
	})

	t.Run("terminal to web", func(t *testing.T) {
		acct, _, _, _ := st.AccountByKey(ctx, "SHA256:term")
		code := auth.NewLinkCode()
		if err := st.CreateLinkCode(ctx, store.LinkCode{Code: code, Direction: store.SSHToWeb, Account: acct, Expires: time.Now().Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		phone := newClient(t, srvURL)
		var peek map[string]string
		if s := phone.call("GET", "/api/v1/link/"+strings.ToLower(strings.ReplaceAll(code, "-", "")), nil, &peek); s != 200 || peek["handle"] != "kestrel2" {
			t.Fatalf("peek %d %v", s, peek)
		}
		if s := phone.call("POST", "/api/v1/link/"+code, struct{}{}, nil); s != 200 {
			t.Fatalf("use %d", s)
		}
		if s := phone.call("POST", "/api/v1/link/"+code, struct{}{}, nil); s != http.StatusNotFound {
			t.Fatalf("used twice: %d", s)
		}
		var page accountResponse
		phone.call("GET", "/api/v1/account", nil, &page)
		if len(page.Sessions) != 2 {
			t.Fatalf("sessions %+v", page.Sessions)
		}
		// The first browser signs the phone out.
		for _, s := range page.Sessions {
			if s.ID != page.Current {
				continue
			}
			if code := b.call("POST", "/api/v1/sessions/revoke", map[string]string{"id": s.ID}, nil); code != 200 {
				t.Fatalf("revoke %d", code)
			}
		}
		if s := phone.call("GET", "/api/v1/account", nil, nil); s != http.StatusUnauthorized {
			t.Fatalf("revoked phone still in: %d", s)
		}
	})

	t.Run("github", func(t *testing.T) {
		g := newClient(t, srvURL)
		// Without the state cookie the callback is refused.
		if s := g.call("GET", "/auth/github/callback?code=c0de&state=forged", nil, nil); s != http.StatusFound {
			t.Fatalf("forged callback %d", s)
		}
		resp, err := g.c.Get(srvURL + "/auth/github")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		for range 3 { // authorize → callback → /account
			loc := resp.Header.Get("Location")
			if !strings.HasPrefix(loc, "http") {
				loc = srvURL + loc
			}
			if strings.Contains(loc, "/account") || strings.Contains(loc, "/signin") {
				if !strings.Contains(loc, "keys=offer") {
					t.Fatalf("landed on %s", loc)
				}
				break
			}
			if resp, err = g.c.Get(loc); err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
		}
		var me meResponse
		g.call("GET", "/api/v1/me", nil, &me)
		if me.Account == nil || me.Account.Handle != "octo-cat" || me.Account.GitHubID != 4242 {
			t.Fatalf("github account %+v", me.Account)
		}
		var offer []offeredKey
		g.call("GET", "/api/v1/github/keys", nil, &offer)
		if len(offer) != 1 || offer[0].Fingerprint != keyFP {
			t.Fatalf("offer %+v", offer)
		}
		var added map[string]int
		g.call("POST", "/api/v1/github/keys", struct{}{}, &added)
		if added["added"] != 1 {
			t.Fatalf("added %v", added)
		}
		if _, h, ok, _ := st.AccountByKey(ctx, keyFP); !ok || h != "octo-cat" {
			t.Fatal("github key does not sign in")
		}

		// Export, then delete with the callsign typed back.
		resp, _ = g.c.Get(srvURL + "/api/v1/export")
		var x store.Export
		_ = json.NewDecoder(resp.Body).Decode(&x)
		_ = resp.Body.Close()
		if x.Account.Handle != "octo-cat" || len(x.Keys) != 1 || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
			t.Fatalf("export %+v", x)
		}
		if s := g.call("POST", "/api/v1/delete", map[string]string{"confirm": "nope"}, nil); s != http.StatusBadRequest {
			t.Fatalf("unconfirmed delete: %d", s)
		}
		if s := g.call("POST", "/api/v1/delete", map[string]string{"confirm": "Octo-Cat"}, nil); s != 200 {
			t.Fatalf("delete: %d", s)
		}
		if _, _, ok, _ := st.AccountByKey(ctx, keyFP); ok {
			t.Fatal("deleted account's key still signs in")
		}
		me = meResponse{}
		g.call("GET", "/api/v1/me", nil, &me)
		if me.Account != nil {
			t.Fatal("still signed in after deletion")
		}
	})

	t.Run("sign out everywhere", func(t *testing.T) {
		if s := b.call("POST", "/api/v1/sessions/revoke-all", struct{}{}, nil); s != 200 {
			t.Fatalf("revoke-all %d", s)
		}
		if s := b.call("GET", "/api/v1/account", nil, nil); s != http.StatusUnauthorized {
			t.Fatalf("still in after sign out everywhere: %d", s)
		}
	})
}
