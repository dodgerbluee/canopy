package httpx

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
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
		c.do(t, "GET", "/api/auth/oidc/settings", "", 403)
		c.do(t, "DELETE", "/api/auth/oidc/settings", "", 403)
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
