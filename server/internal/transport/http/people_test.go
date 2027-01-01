package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"canopy/server/internal/identity"
	"github.com/google/uuid"
)

type client struct {
	e      *testEnv
	cookie *http.Cookie
	csrf   string
}

func (c client) do(t *testing.T, method, path, body string, want int) string {
	t.Helper()
	res := c.e.call(method, path, reqOpts{body: body, contentType: "application/json", cookie: c.cookie, csrf: c.csrf})
	text := bodyString(t, res)
	res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("%s %s = %d, want %d: %s", method, path, res.StatusCode, want, text)
	}
	return text
}
func signIn(t *testing.T, e *testEnv, path, body string) client {
	t.Helper()
	res := e.call("POST", path, reqOpts{body: body, contentType: "application/json"})
	if res.StatusCode != 200 {
		t.Fatalf("%s: %s", path, bodyString(t, res))
	}
	c := client{e: e, cookie: sessionCookie(t, res)}
	var s struct {
		CSRF string `json:"csrfToken"`
	}
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	c.csrf = s.CSRF
	return c
}

func TestInviteAndRoleHTTPBoundaries(t *testing.T) {
	e := userHTTPEnv(t)
	first := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	invite := func(role string) string {
		var out struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(first.do(t, "POST", "/api/auth/garden/invites", `{"role":"`+role+`"}`, 200)), &out); err != nil {
			t.Fatal(err)
		}
		return out.Token
	}
	anon := client{e: e}
	token := invite("ADMIN")
	if list := first.do(t, "GET", "/api/auth/garden", "", 200); strings.Contains(list, token) || !strings.Contains(list, `"invites":[{`) {
		t.Fatalf("invite list: %s", list)
	}
	if offer := anon.do(t, "POST", "/api/auth/invite", `{"token":"`+token+`"}`, 200); !strings.Contains(offer, `"gardenName":"Trees"`) {
		t.Fatalf("offer: %s", offer)
	}
	res := e.call("POST", "/api/auth/invite/accept", reqOpts{body: `{"token":"` + token + `","username":"evil","password":"evil-passphrase"}`, contentType: "application/json", origin: "https://evil.invalid"})
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("cross-origin accept allowed")
	}
	keeper := signIn(t, e, "/api/auth/invite/accept", `{"token":"`+token+`","username":"keeper","password":"keeper-passphrase"}`)
	anon.do(t, "POST", "/api/auth/invite", `{"token":"`+token+`"}`, 410)
	member := signIn(t, e, "/api/auth/invite/accept", `{"token":"`+invite("MEMBER")+`","username":"helper","password":"helper-passphrase"}`)

	// A garden administrator runs the garden but not the installation.
	keeper.do(t, "POST", "/api/auth/garden/invites", `{"role":"MEMBER"}`, 200)
	for _, c := range []client{keeper, member} {
		c.do(t, "GET", "/api/auth/users", "", 403)
		c.do(t, "GET", "/api/auth/logs", "", 403)
		c.do(t, "GET", "/api/auth/oidc/providers", "", 403)
		c.do(t, "DELETE", "/api/auth/oidc/providers/"+uuid.NewString(), "", 403)
	}
	member.do(t, "POST", "/api/auth/garden/invites", `{"role":"MEMBER"}`, 403)
	if list := member.do(t, "GET", "/api/auth/garden", "", 200); !strings.Contains(list, `"invites":[]`) || strings.Contains(list, "lastLoginAt") {
		t.Fatalf("member sees too much: %s", list)
	}
	first.do(t, "GET", "/api/auth/logs?level=WARN", "", 200)

	id := func(c client) string {
		var u struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(c.do(t, "GET", "/api/auth/me", "", 200)), &u)
		return u.ID
	}
	keeper.do(t, "PUT", "/api/auth/garden/people/"+id(first), `{"role":"MEMBER"}`, 403)
	member.do(t, "PUT", "/api/auth/garden/people/"+id(member), `{"role":"ADMIN"}`, 403)
	keeper.do(t, "DELETE", "/api/auth/garden/people/"+id(member), "", 200)
	member.do(t, "GET", "/api/auth/me", "", 401)
	if msg := first.do(t, "DELETE", "/api/auth/users/"+id(first), "", 400); !strings.Contains(msg, "Ask another admin to remove your account.") {
		t.Fatalf("message: %s", msg)
	}
}

func TestSignInLimitsBehindATrustedProxy(t *testing.T) {
	e := userHTTPEnv(t)
	first := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	e.srv.Close()
	users := identity.NewUsers(e.pool, e.sessions)
	users.Hasher = identity.NewPasswordHasher(identity.Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1})
	oidc, err := identity.NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	cfg := e.cfg
	cfg.TrustProxyProto = true
	mux := http.NewServeMux()
	auth := NewAuth(e.owners, e.sessions, identity.NewLoginLimiter(3), cfg, slog.New(slog.DiscardHandler))
	auth.Register(mux)
	auth.EnableUsers(mux, users, oidc)
	try := func(remote, claimed, name string) int {
		r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"`+name+`","password":"wrong-passphrase"}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = remote + ":5000"
		if claimed != "" {
			r.Header.Set(ClientIPHeader, claimed)
			r.Header.Set(PeerIPHeader, "10.0.0.2")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 3 {
		if code := try("127.0.0.1", "203.0.113.7", "gardener"); code != 401 {
			t.Fatalf("attempt %d: %d", i, code)
		}
	}
	if code := try("127.0.0.1", "203.0.113.8", "gardener"); code != 401 {
		t.Fatalf("one device locked the account for the others: %d", code)
	}
	// Many devices together still run into the account's limit.
	for i := range 26 {
		try("127.0.0.1", "203.0.113."+strconv.Itoa(20+i), "gardener")
	}
	if code := try("127.0.0.1", "203.0.113.99", "gardener"); code != 429 {
		t.Fatalf("the account limit is missing: %d", code)
	}
	// One household's addresses count as one device.
	for i := range 3 {
		try("127.0.0.1", "2001:db8::"+strconv.Itoa(i+1), "neighbor")
	}
	if code := try("127.0.0.1", "2001:db8::9", "neighbor"); code != 429 {
		t.Fatalf("another address of the same network started over: %d", code)
	}
	if code := try("127.0.0.1", "203.0.113.7", "someone"); code != 429 {
		t.Fatalf("the address limit is missing: %d", code)
	}
	if code := try("127.0.0.1", "203.0.113.9", "helper"); code != 401 {
		t.Fatalf("one person's mistakes locked out another: %d", code)
	}
	// Only the web server in the same container may name the address.
	for range 3 {
		try("198.51.100.1", "203.0.113.10", "spoof-"+string(rune('a')))
	}
	try("198.51.100.1", "203.0.113.11", "other")
	if code := try("198.51.100.1", "203.0.113.12", "other"); code != 429 {
		t.Fatalf("a client chose its own address: %d", code)
	}
	_ = first
}

// Behind a proxy that was never named, everyone shares its address. One person
// must not be able to guess freely, nor shut the others out.
func TestSharedAddressLocksNobodyElseOut(t *testing.T) {
	e := userHTTPEnv(t)
	signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	e.srv.Close()
	users := identity.NewUsers(e.pool, e.sessions)
	users.Hasher = identity.NewPasswordHasher(identity.Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1})
	oidc, err := identity.NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	cfg := e.cfg
	cfg.TrustProxyProto = true
	mux := http.NewServeMux()
	auth := NewAuth(e.owners, e.sessions, identity.NewLoginLimiter(9), cfg, slog.New(slog.DiscardHandler))
	auth.Register(mux)
	auth.EnableUsers(mux, users, oidc)
	post := func(path, body string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set(ClientIPHeader, "10.0.0.2")
		r.Header.Set(PeerIPHeader, "10.0.0.2")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	try := func(name, password string) int {
		return post("/api/auth/login", `{"username":"`+name+`","password":"`+password+`"}`)
	}
	for range 40 {
		try("made-up", "wrong-passphrase")
	}
	for i := range 12 {
		want := 401
		if i >= 3 {
			want = 429 // the address is used up, so an account gets a third
		}
		if code := try("somebody", "wrong-passphrase"); code != want {
			t.Fatalf("guess %d: %d, want %d", i, code, want)
		}
	}
	if code := try("gardener", "wrong-passphrase"); code != 401 {
		t.Fatalf("a typing mistake was refused: %d", code)
	}
	for range 5 { // signing in clears the account's count
		if code := try("gardener", "garden-passphrase"); code != 200 {
			t.Fatalf("one person locked out another: %d", code)
		}
	}
	for range 30 {
		if code := post("/api/auth/invite", `{"token":"nope"}`); code == 429 {
			t.Fatal("one person used up everyone's invites")
		}
	}
}

func TestSessionShowsVersionAndSelfRemovalSignsOut(t *testing.T) {
	e := userHTTPEnv(t)
	first := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	if s := first.do(t, "GET", "/api/auth/session", "", 200); !strings.Contains(s, `"version":"dev"`) {
		t.Fatalf("session: %s", s)
	}
	if msg := first.do(t, "DELETE", "/api/auth/me", `{"currentPassword":"garden-passphrase"}`, 400); !strings.Contains(msg, "first account") {
		t.Fatalf("message: %s", msg)
	}
	first.do(t, "POST", "/api/auth/users", `{"username":"helper","displayName":"Helper","role":"MEMBER","password":"helper-passphrase","disabled":false}`, 200)
	helper := signIn(t, e, "/api/auth/login", `{"username":"helper","password":"helper-passphrase"}`)
	helper.do(t, "DELETE", "/api/auth/me", `{"currentPassword":"wrong-passphrase"}`, 401)
	helper.do(t, "DELETE", "/api/auth/me", `{"currentPassword":"helper-passphrase"}`, 200)
	helper.do(t, "GET", "/api/auth/me", "", 401)
	if msg := first.do(t, "POST", "/api/auth/oidc/test", `{"issuer":"http://auth.example.com"}`, 200); !strings.Contains(msg, "https://") {
		t.Fatalf("message: %s", msg)
	}
}
