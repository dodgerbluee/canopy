package graphql

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"

	httpx "canopy/server/internal/transport/http"
)

func TestMemberCredentialFieldsCannotUseAliasesOrFragments(t *testing.T) {
	h := NewHandler(NewResolver(nil, slog.New(slog.DiscardHandler)), DefaultLimits(), slog.New(slog.DiscardHandler))
	for _, query := range []string{
		`query { hidden: aiConnections { connections { id } } }`,
		`query { ...Access } fragment Access on Query { agentSettings { enabled } }`,
		`query { ... on Query { agentSettings { endpoint } } }`,
		`mutation { requestExport { problems { message } } }`, // carries the addresses admins set up
		`query { exportJob(id: "00000000-0000-0000-0000-000000000000") { state } }`,
		`query { mine: exportJob(id: "00000000-0000-0000-0000-000000000000") { id } }`,
		`mutation { restoreSoilChannel(channel: "soilmoisture1") { problems { message } } }`,
		`query { integrations { email { host } } }`,
		`mutation { testEmailIntegration(input: {on: true, host: "x", port: 25, username: "", from: "a@example.com", to: "b@example.com", expectedRevision: 0}) { problems { message } } }`,
		`mutation { savePlantNetIntegration(input: {on: true, apiKey: "x", expectedRevision: 0}) { problems { message } } }`,
		`mutation { removeIntegration(kind: EMAIL, expectedRevision: 1) { problems { message } } }`,
		`query { __typename sensorSources { __typename } }`,
		`mutation { updateWorkspace(input: {expectedRevision: 1, displayName: "Mine"}) { problems { message } } }`,
	} {
		data, _ := json.Marshal(map[string]string{"query": query})
		r := httptest.NewRequest("POST", "/api/graphql", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r = r.WithContext(httpx.WithPrincipal(r.Context(), httpx.Principal{Role: "MEMBER"}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("member query status=%d body=%s", w.Code, w.Body.String())
		}
	}
}
