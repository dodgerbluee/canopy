package agentapi_test

import (
	"canopy/server/internal/agentaccess"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestGardenWatchFollowsScopes(t *testing.T) {
	api, m, ws, plant := fixture(t)
	ctx := context.Background()
	call := func(scopes, plants []string) (string, bool) {
		issued, err := m.Save(ctx, agentaccess.ID(ws), agentaccess.SaveInput{ID: uuid.NewString(), Name: "Watcher", Scopes: scopes, PlantIDs: plants, ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		p, err := m.Verify(ctx, issued.Token)
		if err != nil {
			t.Fatal(err)
		}
		r := api.Call(ctx, p, "garden_watch", map[string]any{})
		raw, _ := json.Marshal(r)
		return string(raw), len(r.Problems) == 0
	}
	if raw, ok := call([]string{"garden:read", "care:read", "photos:read"}, nil); !ok || !strings.Contains(raw, "watering") || !strings.Contains(raw, "photo_checks") || !strings.Contains(raw, "\"brief\"") {
		t.Fatal(raw)
	}
	if raw, ok := call([]string{"garden:read", "care:read"}, nil); !ok || strings.Contains(raw, "photo_checks") || strings.Contains(raw, "\"brief\"") {
		t.Fatal(raw)
	}
	if raw, ok := call([]string{"garden:read", "care:read", "photos:read"}, []string{plant}); ok {
		t.Fatal("plant-restricted connection read the whole garden", raw)
	}
}
