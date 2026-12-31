package httpx

import (
	"log/slog"
	"net/http/httptest"
	"testing"
)

func TestOnlyAdminsDownloadExports(t *testing.T) {
	download := NewExportDelivery(nil, t.TempDir(), slog.New(slog.DiscardHandler)).Handler()
	for role, want := range map[string]int{"MEMBER": 403, "": 403, "ADMIN": 404} {
		r := httptest.NewRequest("GET", "/api/exports/not-an-id/download", nil)
		r.SetPathValue("id", "not-an-id")
		w := httptest.NewRecorder()
		download(w, r.WithContext(WithPrincipal(r.Context(), Principal{Role: role})))
		if w.Code != want {
			t.Errorf("role %q: %d, want %d", role, w.Code, want)
		}
	}
}
