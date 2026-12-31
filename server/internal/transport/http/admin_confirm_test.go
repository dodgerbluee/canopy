package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"canopy/server/internal/identity"
)

// Every request that makes an instance admin or replaces a password asks the
// acting admin for their own password, and a refusal leaves nothing behind.
func TestMakingAdminsAndResettingPasswordsTakesYourOwn(t *testing.T) {
	const own = "garden-passphrase"
	setup := func(t *testing.T) (admin client, state func() string, helper, second string) {
		e := userHTTPEnv(t)
		admin = signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"`+own+`","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
		add := func(body string) string {
			var u identity.User
			if err := json.Unmarshal([]byte(admin.do(t, "POST", "/api/auth/users", body, 200)), &u); err != nil {
				t.Fatal(err)
			}
			return u.ID
		}
		helper = add(`{"username":"helper","displayName":"Helper","role":"MEMBER","password":"helper-passphrase"}`)
		second = add(`{"username":"second","displayName":"Second","role":"MEMBER","password":"second-passphrase","instanceAdmin":true,"currentPassword":"` + own + `"}`)
		state = func() string {
			var s string
			if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT string_agg(u::text,'|' ORDER BY id) FROM auth_users u)
 ||(SELECT string_agg(password_hash,'|') FROM owner)||(SELECT string_agg(id::text||coalesce(revoked_at::text,''),'|' ORDER BY id) FROM sessions)`).Scan(&s); err != nil {
				t.Fatal(err)
			}
			return s
		}
		return
	}
	const helperBody = `{"username":"helper","displayName":"Changed","role":"MEMBER"`
	cases := []struct {
		name, method string
		path, body   func(helper, second string) string
	}{
		{"create an instance admin", "POST", func(_, _ string) string { return "/api/auth/users" },
			func(_, _ string) string {
				return `{"username":"third","displayName":"Third","role":"MEMBER","password":"third-passphrase","instanceAdmin":true`
			}},
		{"make someone an instance admin", "PUT", func(h, _ string) string { return "/api/auth/users/" + h },
			func(_, _ string) string { return helperBody + `,"instanceAdmin":true` }},
		{"reset a member's password", "PUT", func(h, _ string) string { return "/api/auth/users/" + h },
			func(_, _ string) string { return helperBody + `,"password":"replaced-passphrase"` }},
		{"reset another admin's password", "PUT", func(_, s string) string { return "/api/auth/users/" + s },
			func(_, _ string) string {
				return `{"username":"second","displayName":"Changed","role":"MEMBER","password":"replaced-passphrase"`
			}},
		{"reset a password while demoting", "PUT", func(_, s string) string { return "/api/auth/users/" + s },
			func(_, _ string) string {
				return `{"username":"second","displayName":"Changed","role":"MEMBER","instanceAdmin":false,"password":"replaced-passphrase"`
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			admin, state, helper, second := setup(t)
			path, body := c.path(helper, second), c.body(helper, second)
			before := state()
			for given, tail := range map[string]string{
				"missing": `}`, "empty": `,"currentPassword":""}`, "wrong": `,"currentPassword":"wrong-passphrase"}`,
				"the other person's": `,"currentPassword":"helper-passphrase"}`,
			} {
				if msg := admin.do(t, c.method, path, body+tail, 401); !strings.Contains(msg, "That password is not right.") {
					t.Errorf("%s: %s", given, msg)
				}
				if state() != before {
					t.Fatalf("%s: something changed after a refusal", given)
				}
			}
			admin.do(t, c.method, path, body+`,"currentPassword":"`+own+`"}`, 200)
			if state() == before {
				t.Fatal("the right password changed nothing")
			}
		})
		t.Run(c.name+", without a password", func(t *testing.T) {
			admin, state, helper, second := setup(t)
			// The first account always has a password; one that joined by single sign-on may not.
			admin.do(t, "POST", "/api/auth/users", `{"username":"acting","displayName":"Acting","role":"MEMBER","password":"acting-passphrase","instanceAdmin":true,"currentPassword":"`+own+`"}`, 200)
			admin = signIn(t, admin.e, "/api/auth/login", `{"username":"acting","password":"acting-passphrase"}`)
			if _, err := admin.e.pool.Exec(context.Background(), "UPDATE auth_users SET password_hash='' WHERE username='acting'"); err != nil {
				t.Fatal(err)
			}
			before := state()
			for _, tail := range []string{`}`, `,"currentPassword":"` + own + `"}`} {
				msg := admin.do(t, c.method, c.path(helper, second), c.body(helper, second)+tail, 403)
				if !strings.Contains(msg, "PASSWORD_REQUIRED") || !strings.Contains(msg, "another instance admin") || !strings.Contains(msg, "admin owner recover") {
					t.Errorf("message: %s", msg)
				}
				if state() != before {
					t.Fatal("something changed after a refusal")
				}
			}
		})
		t.Run(c.name+", limit", func(t *testing.T) {
			admin, state, helper, second := setup(t)
			path, body := c.path(helper, second), c.body(helper, second)
			before, limited := state(), false
			for range 200 {
				res := admin.e.call(c.method, path, reqOpts{body: body + `,"currentPassword":"wrong-passphrase"}`, contentType: "application/json", cookie: admin.cookie, csrf: admin.csrf})
				res.Body.Close()
				if limited = res.StatusCode == 429; limited {
					break
				}
				if res.StatusCode != 401 {
					t.Fatalf("a guess gave %d", res.StatusCode)
				}
			}
			if !limited {
				t.Fatal("guesses are not limited")
			}
			// Even the right password waits, and the same limit covers the account page.
			admin.do(t, c.method, path, body+`,"currentPassword":"`+own+`"}`, 429)
			admin.do(t, "POST", "/api/auth/oidc/link", `{"currentPassword":"`+own+`"}`, 429)
			if state() != before {
				t.Fatal("something changed after a refusal")
			}
		})
	}

	t.Run("your own password too", func(t *testing.T) {
		admin, state, _, _ := setup(t)
		var me identity.User
		if err := json.Unmarshal([]byte(admin.do(t, "GET", "/api/auth/me", "", 200)), &me); err != nil {
			t.Fatal(err)
		}
		before := state()
		admin.do(t, "PUT", "/api/auth/users/"+me.ID, `{"username":"gardener","displayName":"Gardener","role":"ADMIN","password":"chosen-by-a-thief"}`, 401)
		if state() != before {
			t.Fatal("something changed after a refusal")
		}
	})

	t.Run("everything else needs no password", func(t *testing.T) {
		admin, _, helper, second := setup(t)
		admin.do(t, "POST", "/api/auth/users", `{"username":"plain","displayName":"Plain","role":"ADMIN","password":"plain-passphrase"}`, 200)
		put := func(id, body string) { t.Helper(); admin.do(t, "PUT", "/api/auth/users/"+id, body, 200) }
		put(helper, `{"username":"helper","displayName":"Renamed","role":"ADMIN","instanceAdmin":false}`)
		put(helper, `{"username":"helper","displayName":"Renamed","role":"MEMBER","disabled":true}`)
		put(second, `{"username":"second","displayName":"Still one","role":"MEMBER","instanceAdmin":true}`)
		put(second, `{"username":"second","displayName":"No longer","role":"MEMBER","instanceAdmin":false}`)
	})
}

// An invite carries a garden role only, whatever is asked for and whoever asks,
// so it needs no confirmation.
func TestInvitesNeverMakeAnInstanceAdmin(t *testing.T) {
	e := userHTTPEnv(t)
	admin := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	admin.do(t, "POST", "/api/auth/garden/invites", `{"role":"INSTANCE_ADMIN"}`, 400)
	admin.do(t, "POST", "/api/auth/garden/invites", `{"role":"ADMIN","instanceAdmin":true}`, 400)
	for i, role := range []string{"ADMIN", "MEMBER"} {
		var out struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal([]byte(admin.do(t, "POST", "/api/auth/garden/invites", `{"role":"`+role+`"}`, 200)), &out); err != nil {
			t.Fatal(err)
		}
		join := fmt.Sprintf(`{"token":"%s","username":"guest%d","password":"guest-passphrase"`, out.Token, i)
		admin.do(t, "POST", "/api/auth/invite/accept", join+`,"instanceAdmin":true}`, 400)
		guest := signIn(t, e, "/api/auth/invite/accept", join+`}`)
		if me := guest.do(t, "GET", "/api/auth/me", "", 200); !strings.Contains(me, `"instanceAdmin":false`) {
			t.Fatalf("%s invite: %s", role, me)
		}
		guest.do(t, "GET", "/api/auth/users", "", 403)
	}
}
