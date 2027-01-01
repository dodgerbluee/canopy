package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"canopy/server/internal/identity"
)

// A provider can vouch for a connected admin, so whoever chooses it, or turns
// it on, confirms with their own password first.
func TestTrustingAProviderTakesYourOwnPassword(t *testing.T) {
	const own = "garden-passphrase"
	type provider struct {
		name, issuer, client, secret string
		enabled, join                bool
	}
	saved := provider{"Garden ID", "https://auth.example.com", "canopy", "", true, false}
	off := saved
	off.enabled = false
	first := saved
	first.secret = "s"
	firstOff := off
	firstOff.secret = "s"
	with := func(p provider, change func(*provider)) provider { change(&p); return p }
	const path = "/api/auth/oidc/providers"
	body := func(p provider, revision int) string {
		return fmt.Sprintf(`{"displayName":%q,"issuer":%q,"clientId":%q,"clientSecret":%q,"enabled":%t,"autoJoin":%t,"revision":%d`, p.name, p.issuer, p.client, p.secret, p.enabled, p.join, revision)
	}
	// start saves was, if any, and returns the acting admin: the first account, or
	// one that lost its password.
	start := func(t *testing.T, was *provider, passwordless bool) (admin client, save func(body string, want int) string, revision int, state func() string) {
		method, at := "POST", path
		e := userHTTPEnv(t)
		admin = signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"`+own+`","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
		if was != nil {
			var cfg identity.OIDCSettings
			if err := json.Unmarshal([]byte(admin.do(t, "POST", path, body(*was, 0)+`,"currentPassword":"`+own+`"}`, 200)), &cfg); err != nil {
				t.Fatal(err)
			}
			revision, method, at = cfg.Revision, "PUT", path+"/"+cfg.ID
		}
		if passwordless {
			admin.do(t, "POST", "/api/auth/users", `{"username":"acting","displayName":"Acting","role":"MEMBER","password":"acting-passphrase","instanceAdmin":true,"currentPassword":"`+own+`"}`, 200)
			admin = signIn(t, e, "/api/auth/login", `{"username":"acting","password":"acting-passphrase"}`)
			if _, err := e.pool.Exec(context.Background(), "UPDATE auth_users SET password_hash='' WHERE username='acting'"); err != nil {
				t.Fatal(err)
			}
		}
		save = func(body string, want int) string { return admin.do(t, method, at, body, want) }
		state = func() string {
			var s string
			if err := e.pool.QueryRow(context.Background(), "SELECT coalesce(string_agg(c::text,'|'),'') FROM oidc_connections c").Scan(&s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		return
	}
	for _, c := range []struct {
		name string
		was  *provider
		now  provider
	}{
		{"add", nil, first},
		{"add turned off", nil, firstOff},
		{"address", &first, with(first, func(p *provider) { p.issuer = "https://other.example.com" })},
		{"client", &first, with(first, func(p *provider) { p.client = "other" })},
		{"secret", &first, with(saved, func(p *provider) { p.secret = "another" })},
		{"turn on", &firstOff, saved},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, save, revision, state := start(t, c.was, false)
			before := state()
			for _, tail := range []string{`}`, `,"currentPassword":""}`, `,"currentPassword":"wrong-passphrase"}`} {
				if msg := save(body(c.now, revision)+tail, 401); !strings.Contains(msg, "That password is not right.") {
					t.Errorf("message: %s", msg)
				}
				if state() != before {
					t.Fatal("something changed after a refusal")
				}
			}
			save(body(c.now, revision)+`,"currentPassword":"`+own+`"}`, 200)
			if state() == before {
				t.Fatal("the right password changed nothing")
			}
		})
		t.Run(c.name+", without a password", func(t *testing.T) {
			_, save, revision, state := start(t, c.was, true)
			before := state()
			if msg := save(body(c.now, revision)+`,"currentPassword":"acting-passphrase"}`, 403); !strings.Contains(msg, "PASSWORD_REQUIRED") || !strings.Contains(msg, "another instance admin") {
				t.Errorf("message: %s", msg)
			}
			if state() != before {
				t.Fatal("something changed after a refusal")
			}
		})
	}

	t.Run("limit", func(t *testing.T) {
		_, save, _, state := start(t, nil, false)
		for range 100 { // this server allows 100
			save(body(first, 0)+`,"currentPassword":"wrong-passphrase"}`, 401)
		}
		save(body(first, 0)+`,"currentPassword":"`+own+`"}`, 429)
		if state() != "" {
			t.Fatal("something changed after a refusal")
		}
	})

	t.Run("renaming, joining and turning off need none", func(t *testing.T) {
		_, save, revision, _ := start(t, &first, false)
		for _, now := range []provider{
			with(saved, func(p *provider) { p.name = "Renamed" }),
			with(saved, func(p *provider) { p.join = true }),
			off,
		} {
			var cfg identity.OIDCSettings
			if err := json.Unmarshal([]byte(save(body(now, revision)+`}`, 200)), &cfg); err != nil {
				t.Fatal(err)
			}
			revision = cfg.Revision
		}
	})
}

// A stolen session that guesses until it is stopped must not stop its owner's
// other sessions, on any request that asks for the current password.
func TestConfirmationLimitIsPerSession(t *testing.T) {
	e := userHTTPEnv(t)
	stolen := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	own := signIn(t, e, "/api/auth/login", `{"username":"gardener","password":"garden-passphrase"}`)
	const wrong = `"currentPassword":"wrong-passphrase"`
	requests := []struct{ method, path, body string }{
		{"PUT", "/api/auth/me", `{"username":"other","displayName":"G",` + wrong + `}`},
		{"DELETE", "/api/auth/me", `{` + wrong + `}`},
		{"POST", "/api/auth/password", `{"newPassword":"another-passphrase",` + wrong + `}`},
		{"POST", "/api/auth/oidc/link", `{` + wrong + `}`},
		{"POST", "/api/auth/oidc/unlink", `{` + wrong + `}`},
		{"POST", "/api/auth/users", `{"username":"third","displayName":"Third","role":"MEMBER","password":"third-passphrase","instanceAdmin":true,` + wrong + `}`},
		{"POST", "/api/auth/oidc/providers", `{"displayName":"T","issuer":"https://auth.example.com","clientId":"c","clientSecret":"s","enabled":true,` + wrong + `}`},
	}
	for range 100 {
		stolen.do(t, "POST", "/api/auth/oidc/unlink", `{`+wrong+`}`, 401)
	}
	for _, r := range requests {
		stolen.do(t, r.method, r.path, r.body, 429)
		want := 401
		if r.method == "DELETE" {
			want = 400 // the first account cannot be removed at all
		}
		own.do(t, r.method, r.path, r.body, want)
	}
	own.do(t, "POST", "/api/auth/oidc/unlink", `{"currentPassword":"garden-passphrase"}`, 404) // not connected to any
}

// The same refusals through HTTP, where an account without a password starts.
func TestAccountWithoutAPasswordIsRefusedNotWavedThrough(t *testing.T) {
	e := userHTTPEnv(t)
	admin := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	admin.do(t, "POST", "/api/auth/users", `{"username":"helper","displayName":"Helper","role":"MEMBER","password":"helper-passphrase"}`, 200)
	helper := signIn(t, e, "/api/auth/login", `{"username":"helper","password":"helper-passphrase"}`)
	if _, err := e.pool.Exec(context.Background(), "UPDATE auth_users SET password_hash='' WHERE username='helper'"); err != nil {
		t.Fatal(err)
	}
	for _, given := range []string{"", "helper-passphrase"} {
		tail := `"currentPassword":"` + given + `"}`
		for _, r := range []struct{ method, path, body string }{
			{"PUT", "/api/auth/me", `{"username":"other","displayName":"Helper",` + tail},
			{"PUT", "/api/auth/me", `{"username":"helper","displayName":"Helper","email":"new@example.com",` + tail},
			{"POST", "/api/auth/oidc/link", `{` + tail},
			{"POST", "/api/auth/oidc/unlink", `{` + tail},
			{"DELETE", "/api/auth/me", `{` + tail},
		} {
			if msg := helper.do(t, r.method, r.path, r.body, 403); !strings.Contains(msg, "PASSWORD_REQUIRED") {
				t.Errorf("%s %s: %s", r.method, r.path, msg)
			}
		}
	}
	if me := helper.do(t, "GET", "/api/auth/me", "", 200); !strings.Contains(me, `"username":"helper"`) || strings.Contains(me, "new@example.com") {
		t.Fatalf("changed after a refusal: %s", me)
	}
}
