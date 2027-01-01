package httpx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSingleSignOnTestIsLimited(t *testing.T) {
	e := userHTTPEnv(t)
	first := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	var sent atomic.Int64
	huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		block := make([]byte, 1<<16)
		for range 1 << 10 { // 64 MiB
			n, err := w.Write(block)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer huge.Close()
	draft := `{"issuer":"` + huge.URL + `"}`
	if msg := first.do(t, "POST", "/api/auth/oidc/test", draft, 200); !strings.Contains(msg, "far more than provider details") {
		t.Fatalf("message: %s", msg)
	}
	if n := sent.Load(); n > 16<<20 {
		t.Fatalf("read on for %d bytes", n)
	}
	for range 99 { // this server allows 100
		first.do(t, "POST", "/api/auth/oidc/test", `{"issuer":"x"}`, 200)
	}
	first.do(t, "POST", "/api/auth/oidc/test", `{"issuer":"x"}`, 429)
}

func TestConnectingAsksForThePasswordBeforeAnythingElse(t *testing.T) {
	e := userHTTPEnv(t)
	first := signIn(t, e, "/api/auth/setup", `{"username":"gardener","password":"garden-passphrase","workspaceName":"Trees","timezone":"UTC","currency":"USD"}`)
	var asked atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		http.NotFound(w, nil)
	}))
	defer provider.Close()
	saved := first.do(t, "POST", "/api/auth/oidc/providers", `{"displayName":"Test","issuer":"`+provider.URL+`","clientId":"c","clientSecret":"s","enabled":false,"autoJoin":false,"revision":0,"currentPassword":"garden-passphrase"}`, 200)
	var cfg struct{ ID string }
	if err := json.Unmarshal([]byte(saved), &cfg); err != nil {
		t.Fatal(err)
	}
	before := asked.Load()
	for _, path := range []string{"/api/auth/oidc/link", "/api/auth/oidc/unlink"} {
		first.do(t, "POST", path, "", 400)
		first.do(t, "POST", path, `{}`, 401)
		if msg := first.do(t, "POST", path, `{"currentPassword":"wrong-passphrase"}`, 401); !strings.Contains(msg, "INVALID_CREDENTIALS") {
			t.Fatalf("message: %s", msg)
		}
	}
	if asked.Load() != before {
		t.Fatal("the provider was asked without the password")
	}
	link := `{"providerId":"` + cfg.ID + `","currentPassword":"garden-passphrase"}`
	first.do(t, "POST", "/api/auth/oidc/link", link, 400)
	if asked.Load() != before {
		t.Fatal("a provider that is off was asked")
	}
	if _, err := e.pool.Exec(context.Background(), "UPDATE oidc_connections SET enabled=true"); err != nil {
		t.Fatal(err)
	}
	if msg := first.do(t, "POST", "/api/auth/oidc/link", link, 400); !strings.Contains(msg, "CONNECTION_FAILED") || asked.Load() == before {
		t.Fatalf("the right password went no further: %s", msg)
	}
	// Every kind of account change counts towards the same limit.
	for range 95 { // the provider was saved with one
		first.do(t, "PUT", "/api/auth/me", `{"username":"other","displayName":"G","currentPassword":"wrong-passphrase"}`, 401)
	}
	for _, path := range []string{"/api/auth/oidc/link", "/api/auth/oidc/unlink"} {
		first.do(t, "POST", path, `{"currentPassword":"garden-passphrase"}`, 429)
	}
}
