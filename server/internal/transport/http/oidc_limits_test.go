package httpx

import (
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
	if msg := first.do(t, "POST", "/api/auth/oidc/test", draft, 400); !strings.Contains(msg, "far more than provider details") {
		t.Fatalf("message: %s", msg)
	}
	if n := sent.Load(); n > 16<<20 {
		t.Fatalf("read on for %d bytes", n)
	}
	for range 99 { // this server allows 100
		first.do(t, "POST", "/api/auth/oidc/test", `{"issuer":"x"}`, 400)
	}
	first.do(t, "POST", "/api/auth/oidc/test", `{"issuer":"x"}`, 429)
}
