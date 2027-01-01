package httpx

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"canopy/server/internal/identity"
	"github.com/go-jose/go-jose/v4"
)

// fakeProvider signs in whoever the test names, at once.
type fakeProvider struct {
	*httptest.Server
	subject, username string
	nonce             string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := func(v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			answer(map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			answer(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k", Use: "sig", Algorithm: "RS256"}}})
		case "/authorize":
			p.nonce = r.URL.Query().Get("nonce")
			http.Redirect(w, r, r.URL.Query().Get("redirect_uri")+"?code=c&state="+url.QueryEscape(r.URL.Query().Get("state")), 303)
		case "/token":
			signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k"))
			data, _ := json.Marshal(map[string]any{"iss": p.URL, "aud": "canopy", "sub": p.subject, "nonce": p.nonce, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "name": "Some Person", "preferred_username": p.username, "email": "gardener@example.com", "email_verified": true})
			signed, _ := signer.Sign(data)
			token, _ := signed.CompactSerialize()
			answer(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": token})
		}
	}))
	t.Cleanup(p.Close)
	return p
}

type connectEnv struct {
	*testEnv
	t          *testing.T
	admin      client
	provider   *fakeProvider
	providerID string
}

const connectOwn = "garden-passphrase"

func newConnectEnv(t *testing.T, autoJoin bool, limit int) *connectEnv {
	e := newTestEnv(t, false)
	e.srv.Close()
	users := identity.NewUsers(e.pool, e.sessions)
	users.Hasher = identity.NewPasswordHasher(identity.Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1})
	mux := http.NewServeMux()
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	oidc, err := identity.NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	auth := NewAuth(e.owners, e.sessions, identity.NewLoginLimiter(limit), e.cfg, slog.New(slog.DiscardHandler))
	auth.Register(mux)
	auth.EnableUsers(mux, users, oidc)
	c := &connectEnv{testEnv: e, t: t, provider: newFakeProvider(t)}
	c.admin = signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"`+connectOwn+`","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	c.admin.do(t, "POST", "/api/auth/users", `{"username":"sam","displayName":"Sam","role":"MEMBER","password":"sam-passphrase"}`, 200)
	join := "false"
	if autoJoin {
		join = "true"
	}
	c.providerID = c.addProvider("Garden ID", c.provider, join)
	return c
}

// addProvider saves one that is on and returns its ID.
func (c *connectEnv) addProvider(name string, p *fakeProvider, join string) string {
	c.t.Helper()
	var saved struct{ ID string }
	if err := json.Unmarshal([]byte(c.admin.do(c.t, "POST", "/api/auth/oidc/providers", `{"displayName":"`+name+`","issuer":"`+p.URL+`","clientId":"canopy","clientSecret":"s","enabled":true,"autoJoin":`+join+`,"revision":0,"currentPassword":"`+connectOwn+`"}`, 200)), &saved); err != nil {
		c.t.Fatal(err)
	}
	return saved.ID
}
func (c *connectEnv) exec(sql string, args ...any) {
	c.t.Helper()
	if _, err := c.pool.Exec(context.Background(), sql, args...); err != nil {
		c.t.Fatal(err)
	}
}
func (c *connectEnv) count(sql string) (n int) {
	c.t.Helper()
	if err := c.pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		c.t.Fatal(err)
	}
	return
}

// browser keeps cookies like a person's browser does.
type browser struct {
	c   *connectEnv
	jar *cookiejar.Jar
}

func (c *connectEnv) browser() browser {
	jar, _ := cookiejar.New(nil)
	return browser{c, jar}
}

// sso goes through the provider as that person and returns where it ends.
func (b browser) sso(subject, username string) string {
	b.c.t.Helper()
	return b.ssoWith(b.c.provider, "", subject, username)
}

// ssoWith is sso through the provider behind another button.
func (b browser) ssoWith(p *fakeProvider, identifier, subject, username string) string {
	b.c.t.Helper()
	p.subject, p.username = subject, username
	hc := http.Client{Jar: b.jar, CheckRedirect: func(r *http.Request, _ []*http.Request) error {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/authorize" {
			return nil
		}
		return http.ErrUseLastResponse
	}}
	res, err := hc.Get(b.c.srv.URL + strings.TrimSuffix("/api/auth/oidc/start/"+identifier, "/"))
	if err != nil {
		b.c.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}
func (b browser) do(method, path, body string, want int) string {
	b.c.t.Helper()
	req, _ := http.NewRequest(method, b.c.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", b.c.srv.URL)
	res, err := (&http.Client{Jar: b.jar}).Do(req)
	if err != nil {
		b.c.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		b.c.t.Fatalf("%s %s %s: %d, want %d: %s", method, path, body, res.StatusCode, want, data)
	}
	return string(data)
}
func (b browser) connect(password string, want int) string {
	b.c.t.Helper()
	return b.do("POST", "/api/auth/oidc/connect", `{"password":"`+password+`"}`, want)
}
func (b browser) signedInAs(username string) {
	b.c.t.Helper()
	if me := b.do("GET", "/api/auth/me", "", 200); !strings.Contains(me, `"username":"`+username+`"`) {
		b.c.t.Fatalf("signed in as %s", me)
	}
}

const (
	accounts   = "SELECT count(*) FROM auth_users"
	identities = "SELECT count(*) FROM oidc_identities"
	pendings   = "SELECT count(*) FROM oidc_pending_links"
)

func TestConnectYourAccount(t *testing.T) {
	for name, autoJoin := range map[string]bool{"invite only": false, "auto-join": true} {
		t.Run(name, func(t *testing.T) {
			c := newConnectEnv(t, autoJoin, 100)
			b := c.browser()
			// Only the letters' case and outer spaces differ from the username here.
			if to := b.sso("person-1", " SAM "); to != "/connect-account" {
				t.Fatalf("sent to %q", to)
			}
			if got := b.do("GET", "/api/auth/oidc/connect", "", 200); got != `{"username":"sam","provider":"Garden ID"}`+"\n" {
				t.Fatalf("offer: %s", got)
			}
			b.do("GET", "/api/auth/me", "", 401) // not signed in by the provider alone
			for _, wrong := range []string{"", "wrong-passphrase", connectOwn} {
				if msg := b.connect(wrong, 401); !strings.Contains(msg, "That password is not right.") {
					t.Fatalf("message: %s", msg)
				}
			}
			if c.count(identities) != 0 || c.count(accounts) != 2 {
				t.Fatal("a wrong password changed something")
			}
			b.connect("sam-passphrase", 200)
			b.signedInAs("sam")
			if c.count(identities) != 1 || c.count(accounts) != 2 || c.count(pendings) != 0 {
				t.Fatal("not connected exactly once")
			}
			// It works once, and from now on signing in just works.
			b.connect("sam-passphrase", 410)
			next := c.browser()
			if to := next.sso("person-1", "renamed-there"); to != "/" {
				t.Fatalf("next sign-in went to %q", to)
			}
			next.signedInAs("sam")
			// Someone else with that name cannot take it over.
			if to := c.browser().sso("person-2", "sam"); to != "/login?oidc=taken" {
				t.Fatalf("second identity went to %q", to)
			}
			if c.count(accounts) != 2 {
				t.Fatal("a second account was made")
			}
		})
	}
}

func TestConnectOfferEnds(t *testing.T) {
	c := newConnectEnv(t, true, 100)
	fresh := func() browser {
		t.Helper()
		b := c.browser()
		if to := b.sso("person-1", "sam"); to != "/connect-account" {
			t.Fatalf("sent to %q", to)
		}
		return b
	}
	samID := func() string {
		var id string
		if err := c.pool.QueryRow(context.Background(), "SELECT id::text FROM auth_users WHERE username='sam'").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}()
	edit := func(extra string) {
		t.Helper()
		c.admin.do(t, "PUT", "/api/auth/users/"+samID, `{"username":"sam","displayName":"Sam",`+extra+`}`, 200)
	}
	gone := func(why string, b browser, password string) {
		t.Helper()
		b.do("GET", "/api/auth/oidc/connect", "", 410)
		if msg := b.connect(password, 410); !strings.Contains(msg, "expired or was already used") {
			t.Fatalf("%s: %s", why, msg)
		}
		if c.count(identities) != 0 {
			t.Fatalf("%s: connected anyway", why)
		}
	}

	b := fresh()
	gone("another browser", c.browser(), "sam-passphrase")
	b.do("GET", "/api/auth/oidc/connect", "", 200)
	if n := c.count("SELECT count(*) FROM oidc_pending_links WHERE expires_at>now()+interval '9 minutes' AND expires_at<=now()+interval '10 minutes'"); n != 1 {
		t.Fatal("does not last ten minutes")
	}
	c.exec("UPDATE oidc_pending_links SET expires_at=now()-interval '1 second'")
	gone("expired", b, "sam-passphrase")

	b = fresh()
	b.do("DELETE", "/api/auth/oidc/connect", "", 200)
	if c.count(pendings) != 0 {
		t.Fatal("cancelling kept the offer")
	}
	gone("cancelled", b, "sam-passphrase")

	b = fresh()
	second := fresh()
	gone("replaced by a newer sign-in", b, "sam-passphrase")
	second.do("GET", "/api/auth/oidc/connect", "", 200)

	b = fresh()
	edit(`"role":"MEMBER","password":"new-sam-passphrase","currentPassword":"` + connectOwn + `"`)
	gone("new password", b, "new-sam-passphrase")
	b = fresh()
	edit(`"role":"ADMIN"`)
	gone("new role", b, "new-sam-passphrase")
	b = fresh()
	edit(`"role":"ADMIN","disabled":true`)
	edit(`"role":"ADMIN","disabled":false`)
	gone("disabled for a while", b, "new-sam-passphrase")
	b = fresh()
	c.exec("UPDATE auth_users SET username='other' WHERE username='sam'")
	gone("renamed", b, "new-sam-passphrase")
	c.exec("UPDATE auth_users SET username='sam' WHERE username='other'")
	b = fresh()
	c.exec("UPDATE oidc_connections SET revision=revision+1")
	gone("provider changed", b, "new-sam-passphrase")

	b = fresh()
	req, _ := http.NewRequest("POST", c.srv.URL+"/api/auth/oidc/connect", strings.NewReader(`{"password":"new-sam-passphrase"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.invalid")
	res, err := (&http.Client{Jar: b.jar}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("another site connected an account")
	}
	b.connect("new-sam-passphrase", 200)
}

func TestConnectRefusals(t *testing.T) {
	for name, autoJoin := range map[string]bool{"invite only": false, "auto-join": true} {
		t.Run(name, func(t *testing.T) {
			c := newConnectEnv(t, autoJoin, 100)
			went := func(subject, username, want string) {
				t.Helper()
				if to := c.browser().sso(subject, username); to != want {
					t.Fatalf("%q went to %q, want %q", username, to, want)
				}
				if c.count(pendings) != 0 {
					t.Fatal("an offer was made")
				}
			}
			c.exec("UPDATE auth_users SET disabled=true WHERE username='sam'")
			went("person-1", "sam", "/login?oidc=disabled")
			c.exec("UPDATE auth_users SET disabled=false,password_hash='' WHERE username='sam'")
			went("person-1", "sam", "/login?oidc=nopassword")
			if c.count(accounts) != 2 || c.count(identities) != 0 {
				t.Fatal("a refusal changed something")
			}
			// Names that no account here can have match nobody, even when they look alike.
			odd := []string{"", "sam rivers", "sam@example.com", "sam\x00", "s\u0430m", "sam\u200b", "../sam", "sam'--"}
			for i, username := range odd {
				want := "/login?oidc=unlinked"
				if autoJoin {
					want = "/"
				}
				went("odd-"+string(rune('a'+i)), username, want)
			}
			if autoJoin {
				if c.count("SELECT count(*) FROM auth_users WHERE username LIKE 'sso-%'") != len(odd) {
					t.Fatal("newcomers without a usable name did not join")
				}
				went("person-9", "Newcomer", "/")
				if c.count("SELECT count(*) FROM auth_users WHERE username='newcomer' AND role='MEMBER' AND NOT instance_admin") != 1 {
					t.Fatal("a newcomer with a free name did not get it")
				}
				// A linked account that is disabled stays out, and says why.
				c.exec("UPDATE auth_users SET disabled=true WHERE username='newcomer'")
				went("person-9", "newcomer", "/login?oidc=disabled")
			}
			if c.count("SELECT count(*) FROM auth_users WHERE username LIKE 'sam%'") != 1 {
				t.Fatal("a second account was made")
			}
		})
	}
}

// Connecting and the sign-in form share one count, so neither adds guesses.
func TestConnectCountsAgainstSignIn(t *testing.T) {
	c := newConnectEnv(t, false, 10)
	b := c.browser()
	b.sso("person-1", "sam")
	for range 6 {
		b.connect("wrong-passphrase", 401)
	}
	for range 4 {
		b.do("POST", "/api/auth/login", `{"username":"sam","password":"wrong-passphrase"}`, 401)
	}
	b.connect("sam-passphrase", 429)
	b.do("POST", "/api/auth/login", `{"username":"sam","password":"sam-passphrase"}`, 429)
	// Starting over with the provider does not start the count over.
	again := c.browser()
	again.sso("person-1", "sam")
	again.connect("sam-passphrase", 429)
	if c.count(identities) != 0 {
		t.Fatal("connected past the limit")
	}
	// Other accounts are not affected.
	c.browser().do("POST", "/api/auth/login", `{"username":"gardener","password":"`+connectOwn+`"}`, 200)
}

func TestConnectAtOnceWorksOnce(t *testing.T) {
	c := newConnectEnv(t, false, 100)
	b := c.browser()
	b.sso("person-1", "sam")
	statuses := make(chan int, 8)
	for range 8 {
		go func() {
			res, err := (&http.Client{Jar: b.jar}).Post(c.srv.URL+"/api/auth/oidc/connect", "application/json", strings.NewReader(`{"password":"sam-passphrase"}`))
			if err != nil {
				statuses <- 0
				return
			}
			res.Body.Close()
			statuses <- res.StatusCode
		}()
	}
	worked := 0
	for range 8 {
		switch code := <-statuses; code {
		case 200:
			worked++
		case 410:
		default:
			t.Errorf("status %d", code)
		}
	}
	if worked != 1 || c.count(identities) != 1 {
		t.Fatalf("worked %d times", worked)
	}
}

// Following an invite with a taken username connects instead, and keeps the invite.
func TestConnectThroughAnInviteKeepsIt(t *testing.T) {
	c := newConnectEnv(t, false, 100)
	var invite struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal([]byte(c.admin.do(t, "POST", "/api/auth/garden/invites", `{"role":"ADMIN"}`, 200)), &invite)
	b := c.browser()
	var start struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal([]byte(b.do("POST", "/api/auth/invite/oidc", `{"token":"`+invite.Token+`","providerId":"`+c.providerID+`"}`, 200)), &start)
	c.provider.subject, c.provider.username = "person-1", "sam"
	hc := http.Client{Jar: b.jar, CheckRedirect: func(r *http.Request, _ []*http.Request) error {
		if r.URL.Path == "/connect-account" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := hc.Get(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Header.Get("Location") != "/connect-account" {
		t.Fatalf("went to %s", res.Request.URL)
	}
	b.connect("sam-passphrase", 200)
	if c.count("SELECT count(*) FROM auth_users WHERE username='sam' AND role='MEMBER'") != 1 {
		t.Fatal("the invite changed an existing account")
	}
	b.do("POST", "/api/auth/invite", `{"token":"`+invite.Token+`"}`, 200)
}

// Who may disconnect someone, and what each refusal says.
func TestAdminDisconnectsOverHTTP(t *testing.T) {
	e := newConnectEnv(t, true, 100)
	ctx := context.Background()
	e.admin.do(t, "POST", "/api/auth/users", `{"username":"helper","displayName":"Helper","role":"ADMIN","password":"helper-passphrase"}`, 200)
	helper := signIn(t, e.testEnv, "/api/auth/login", `{"username":"helper","password":"helper-passphrase"}`)
	id := func(name string) (id string) {
		if err := e.pool.QueryRow(ctx, "SELECT id::text FROM auth_users WHERE username=$1", name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return
	}
	path := func(name string) string { return "/api/auth/users/" + id(name) + "/oidc/" + e.providerID }
	refused := func(c client, name string, status int, want string) {
		t.Helper()
		if msg := c.do(t, "DELETE", path(name), "", status); !strings.Contains(msg, want) {
			t.Errorf("%s: %s", name, msg)
		}
	}
	var own string
	if err := e.pool.QueryRow(ctx, "SELECT username FROM auth_users WHERE instance_admin").Scan(&own); err != nil {
		t.Fatal(err)
	}
	refused(helper, own, 403, "admin")
	refused(e.admin, own, 403, "under Settings")
	refused(e.admin, "helper", 404, "not connected")
	if _, err := e.pool.Exec(ctx, "INSERT INTO oidc_identities(provider_id,issuer,subject,user_id) SELECT p.id,p.issuer,'h',u.id FROM auth_users u,oidc_connections p WHERE username='helper'"); err != nil {
		t.Fatal(err)
	}
	var hash string
	if err := e.pool.QueryRow(ctx, "SELECT password_hash FROM auth_users WHERE username='helper'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	set := func(hash string) {
		if _, err := e.pool.Exec(ctx, "UPDATE auth_users SET password_hash=$1 WHERE username='helper'", hash); err != nil {
			t.Fatal(err)
		}
	}
	set("")
	refused(e.admin, "helper", 409, "Set a password first, or they can’t get in.")
	set(hash)
	helper.do(t, "GET", "/api/auth/me", "", 200)
	epoch := "SELECT browser_epoch FROM auth_users WHERE username='helper'"
	var before, after int
	if err := e.pool.QueryRow(ctx, epoch).Scan(&before); err != nil {
		t.Fatal(err)
	}
	e.admin.do(t, "DELETE", path("helper"), "", 200)
	helper.do(t, "GET", "/api/auth/me", "", 401)
	if err := e.pool.QueryRow(ctx, epoch).Scan(&after); err != nil || after <= before {
		t.Fatalf("their browsers are still known: %d then %d, %v", before, after, err)
	}
}

// An account that is connected to one provider can still be connected to
// another, and each button leads to its own.
func TestConnectASecondProvider(t *testing.T) {
	c := newConnectEnv(t, true, 100)
	second := newFakeProvider(t)
	c.addProvider("Work login", second, "true")
	options := c.browser().do("GET", "/api/auth/options", "", 200)
	if !strings.Contains(options, `"identifier":"garden-id","name":"Garden ID"`) || strings.Index(options, `"identifier":"work-login"`) < strings.Index(options, "garden-id") {
		t.Fatalf("buttons: %s", options)
	}
	b := c.browser()
	b.ssoWith(c.provider, "garden-id", "person-1", "sam")
	b.connect("sam-passphrase", 200)
	b = c.browser()
	if to := b.ssoWith(second, "work-login", "person-1", "sam"); to != "/connect-account" {
		t.Fatalf("sent to %q", to)
	}
	if got := b.do("GET", "/api/auth/oidc/connect", "", 200); !strings.Contains(got, "Work login") {
		t.Fatalf("offer: %s", got)
	}
	b.connect("sam-passphrase", 200)
	b.signedInAs("sam")
	for p, identifier := range map[*fakeProvider]string{c.provider: "garden-id", second: "work-login"} {
		next := c.browser()
		if to := next.ssoWith(p, identifier, "person-1", "sam"); to != "/" {
			t.Fatalf("%s went to %q", identifier, to)
		}
		next.signedInAs("sam")
	}
	if c.count(accounts) != 2 || c.count(identities) != 2 {
		t.Fatal("not one account with two connections")
	}
	if to := c.browser().ssoWith(second, "nothing", "person-1", "sam"); to != "/login?oidc=failed" {
		t.Fatalf("an unknown button went to %q", to)
	}
	if got := c.admin.do(t, "DELETE", "/api/auth/oidc/providers/"+c.providerID, "", 200); !strings.Contains(got, `"disconnected":1`) {
		t.Fatalf("removed: %s", got)
	}
	if to := c.browser().ssoWith(second, "work-login", "person-1", "sam"); to != "/" {
		t.Fatalf("the other one went to %q", to)
	}
	c.admin.do(t, "DELETE", "/api/auth/oidc/providers/"+c.providerID, "", 404)
	c.admin.do(t, "DELETE", "/api/auth/oidc/providers/x", "", 404)
}
