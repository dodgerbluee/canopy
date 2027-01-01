package graphql

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"canopy/server/internal/aiconnection"
	"canopy/server/internal/integration"
	"canopy/server/internal/platform"
	httpx "canopy/server/internal/transport/http"
)

func TestAdminSavesEmailAndNeverGetsThePasswordBack(t *testing.T) {
	e := newEnv(t, DefaultLimits())
	log := slog.New(slog.DiscardHandler)
	vault, err := aiconnection.LoadVault(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	r := NewResolverFromPool(e.pool, log)
	r.Integrations = integration.New(e.pool, vault, platform.Config{})
	h := NewHandler(r, DefaultLimits(), log)
	admin := httpx.Principal{WorkspaceID: e.wsID, OwnerID: e.ownerID, UserID: e.ownerID, Role: "ADMIN"}
	run := func(query string) string {
		t.Helper()
		out, err := (&AgentExecutor{h}).Execute(t.Context(), admin, query, nil)
		if err != nil {
			t.Fatal(err)
		}
		text, _ := json.Marshal(out)
		return string(text)
	}
	const fields = `email { host status { source on hasSecret revision error } } plantNet { status { source } }`
	save := `mutation { saveEmailIntegration(input: {on: true, host: "mail.example.com", port: 587, username: "garden", password: "made-up-password", from: "a@example.com", to: "b@example.com", expectedRevision: 0}) { integrations { ` + fields + ` } problems { code field } } }`
	for _, text := range []string{run(save), run(`{ integrations { ` + fields + ` } }`)} {
		if !strings.Contains(text, `mail.example.com`) || !strings.Contains(text, `APP`) || !strings.Contains(text, `NONE`) || strings.Contains(text, "made-up-password") {
			t.Fatalf("answer: %s", text)
		}
	}
	if text := run(save); !strings.Contains(text, "CONFLICT") {
		t.Fatalf("an outdated change was saved: %s", text)
	}
}
