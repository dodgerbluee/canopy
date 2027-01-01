package httpx

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"canopy/server/internal/platform"
)

// Admin > Logs shows sign-ins, changes and refusals, and nothing anyone typed.
func TestLogsShowWhatHappenedWithoutPrivateContent(t *testing.T) {
	e, auth := limitedEnv(t, 100)
	logs := platform.NewLogBuffer(200)
	auth.log = logs.Wrap(slog.New(slog.NewTextHandler(io.Discard, nil)))
	admin := signIn(t, e, "/api/auth/setup", gardenSetup)
	admin.do(t, "POST", "/api/auth/users", `{"username":"helper","displayName":"Helper","role":"MEMBER","password":"helper-passphrase"}`, 200)
	e.tryLogin("helper", "typed-in-the-wrong-place", nil)
	helper := signIn(t, e, "/api/auth/login", `{"username":"helper","password":"helper-passphrase"}`)
	helper.do(t, "GET", "/api/auth/users", "", 403)
	helper.do(t, "PUT", "/api/auth/me", `{"username":"helper","displayName":"Secret Name","currentPassword":""}`, 200)
	helper.do(t, "PUT", "/api/auth/me", `{"username":"helper2","displayName":"Helper","currentPassword":"not-my-passphrase"}`, 401)
	helper.do(t, "POST", "/api/auth/password", `{"currentPassword":"helper-passphrase","newPassword":"helper-passphrase-2"}`, 200)
	text := ""
	for _, entry := range logs.Recent(slog.LevelDebug, 200) {
		text += entry.Level + " " + entry.Message + " " + strings.ReplaceAll(entry.Detail, "\n", " ") + "\n"
	}
	for _, want := range []string{
		"INFO auth.login_success", "WARN auth.wrong_password source: 127.0.0.1 path: /api/auth/login", "path: /api/auth/me",
		"WARN request refused code: FORBIDDEN method: GET path: /api/auth/users",
		"INFO auth.profile_changed", "INFO auth.password_change",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	for _, private := range []string{"passphrase", "typed-in", "Secret Name", "helper"} {
		if strings.Contains(text, private) {
			t.Errorf("%q is in the log:\n%s", private, text)
		}
	}
}
