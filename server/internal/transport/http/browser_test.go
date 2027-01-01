package httpx

import (
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"canopy/server/internal/identity"
)

// limitedEnv is an installation without a trusted proxy that allows limit tries.
func limitedEnv(t *testing.T, limit int) (*testEnv, *Auth) {
	t.Helper()
	e := newTestEnv(t, false)
	e.srv.Close()
	users := identity.NewUsers(e.pool, e.sessions)
	users.Hasher = identity.NewPasswordHasher(identity.Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1})
	oidc, err := identity.NewOIDC(users, filepath.Join(t.TempDir(), "oidc.key"), "http://localhost:7080")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	auth := NewAuth(e.owners, e.sessions, identity.NewLoginLimiter(limit), e.cfg, slog.New(slog.DiscardHandler))
	auth.Register(mux)
	auth.EnableUsers(mux, users, oidc)
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e, auth
}

// tryLogin signs in with a mark, or as an unknown browser when it is nil. It
// returns the mark that comes back.
func (e *testEnv) tryLogin(username, password string, mark *http.Cookie) (int, *http.Cookie) {
	e.t.Helper()
	res := e.call("POST", "/api/auth/login", reqOpts{body: `{"username":"` + username + `","password":"` + password + `"}`, contentType: "application/json", cookie: mark})
	defer res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == knownBrowserCookie {
			return res.StatusCode, c
		}
	}
	return res.StatusCode, nil
}

const gardenSetup = `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`

func TestStrangersCannotLockAKnownBrowserOut(t *testing.T) {
	e, _ := limitedEnv(t, 4)
	admin := signIn(t, e, "/api/auth/setup", gardenSetup)
	admin.do(t, "POST", "/api/auth/users", `{"username":"helper","displayName":"Helper","role":"MEMBER","password":"helper-passphrase"}`, 200)
	code, mark := e.tryLogin("gardener", "garden-passphrase", nil)
	if code != 200 || mark == nil || !mark.HttpOnly || mark.SameSite != http.SameSiteStrictMode {
		t.Fatalf("sign-in: %d %+v", code, mark)
	}
	_, helper := e.tryLogin("helper", "helper-passphrase", nil)
	for range 20 {
		e.tryLogin("gardener", "wrong-passphrase", nil)
	}
	if code, _ = e.tryLogin("gardener", "garden-passphrase", nil); code != 429 {
		t.Fatalf("guessing is not limited: %d", code)
	}
	forged := *mark
	body, signature, _ := strings.Cut(mark.Value, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(body)
	forged.Value = base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(raw), `"expires":1`, `"expires":9`, 1))) + "." + signature
	unsigned := *mark
	unsigned.Value, _, _ = strings.Cut(mark.Value, ".")
	for name, other := range map[string]*http.Cookie{"someone else's": helper, "a changed": &forged, "an unsigned": &unsigned} {
		if code, _ = e.tryLogin("gardener", "garden-passphrase", other); code != 429 {
			t.Fatalf("%s mark got past the limit: %d", name, code)
		}
	}
	if code, _ = e.tryLogin("gardener", "garden-passphrase", mark); code != 200 {
		t.Fatalf("strangers locked the owner out: %d", code)
	}
	// A known browser has a limit too.
	for range 4 {
		if code, _ = e.tryLogin("gardener", "wrong-passphrase", mark); code != 401 {
			t.Fatalf("known browser: %d", code)
		}
	}
	if code, _ = e.tryLogin("gardener", "garden-passphrase", mark); code != 429 {
		t.Fatalf("a known browser guesses without a limit: %d", code)
	}
}

// A browser that was signed in before marks existed gets one when it returns,
// and a mark ends with the password, role or sessions it was made under.
func TestKnownBrowserMarksComeAndGo(t *testing.T) {
	e, auth := limitedEnv(t, 100)
	admin := signIn(t, e, "/api/auth/setup", gardenSetup)
	admin.do(t, "POST", "/api/auth/users", `{"username":"helper","displayName":"Helper","role":"MEMBER","password":"helper-passphrase"}`, 200)
	var users []identity.User
	if err := json.Unmarshal([]byte(admin.do(t, "GET", "/api/auth/users", "", 200)), &users); err != nil {
		t.Fatal(err)
	}
	helper := users[1].ID
	known := func(mark string) bool {
		_, ok, err := auth.users.SigningIn(t.Context(), "helper", mark)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	password := "helper-passphrase"
	for name, change := range map[string]string{
		"new password": `{"username":"helper","displayName":"Helper","role":"MEMBER","password":"another-passphrase","currentPassword":"garden-passphrase"}`,
		"other role":   `{"username":"helper","displayName":"Helper","role":"ADMIN"}`,
		"disabled":     `{"username":"helper","displayName":"Helper","role":"MEMBER","disabled":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			session := signIn(t, e, "/api/auth/login", `{"username":"helper","password":"`+password+`"}`)
			res := e.get(session.cookie)
			res.Body.Close()
			mark := ""
			for _, c := range res.Cookies() {
				if c.Name == knownBrowserCookie {
					mark = c.Value
				}
			}
			if !known(mark) {
				t.Fatal("loading the page left no mark")
			}
			admin.do(t, "PUT", "/api/auth/users/"+helper, change, 200)
			admin.do(t, "PUT", "/api/auth/users/"+helper, `{"username":"helper","displayName":"Helper","role":"MEMBER"}`, 200)
			if known(mark) {
				t.Fatal("the mark outlived the change")
			}
			if name == "new password" {
				password = "another-passphrase"
			}
		})
	}
}

// Clients that send only a password try the first account, so they share its count.
func TestBlankUsernameCountsAsTheFirstAccount(t *testing.T) {
	e, _ := limitedEnv(t, 5)
	signIn(t, e, "/api/auth/setup", gardenSetup)
	if code, _ := e.tryLogin("", "garden-passphrase", nil); code != 200 {
		t.Fatalf("password-only sign-in: %d", code)
	}
	for _, name := range []string{"gardener", " Gardener", "gardener", "gardener"} {
		if code, _ := e.tryLogin(name, "wrong-passphrase", nil); code != 401 {
			t.Fatalf("%q: %d", name, code)
		}
	}
	for _, name := range []string{"", "gardener"} {
		if code, _ := e.tryLogin(name, "garden-passphrase", nil); code != 429 {
			t.Fatalf("%q has tries of its own: %d", name, code)
		}
	}
}

// Made-up names cost a hash each. They must leave room for people who are known.
func TestStrangersLeaveRoomInTheQueue(t *testing.T) {
	e, auth := limitedEnv(t, 100)
	signIn(t, e, "/api/auth/setup", gardenSetup)
	_, mark := e.tryLogin("gardener", "garden-passphrase", nil)
	for range identity.StrangerTurns {
		auth.strangers <- struct{}{}
	}
	if code, _ := e.tryLogin("made-up", "wrong-passphrase", nil); code != 503 {
		t.Fatalf("one stranger too many: %d", code)
	}
	if code, _ := e.tryLogin("gardener", "garden-passphrase", mark); code != 200 {
		t.Fatalf("strangers filled the queue: %d", code)
	}
}
