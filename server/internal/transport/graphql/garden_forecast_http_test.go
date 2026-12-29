package graphql

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"canopy/server/internal/care/weather"
	"canopy/server/internal/garden"
	"canopy/server/internal/platform"
)

// coldSpell freezes every night, so today's frost is never the first one.
func coldSpell(t *testing.T, calls *atomic.Int32) *weather.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		z, _ := time.LoadLocation("America/Chicago")
		today := time.Now().In(z)
		var days []string
		var hi, lo, rain, chance, et, wind []float64
		for i := -7; i < 7; i++ {
			days = append(days, today.AddDate(0, 0, i).Format(time.DateOnly))
			hi, lo, rain, chance, et, wind = append(hi, 6), append(lo, -4), append(rain, 0), append(chance, 5), append(et, 1), append(wind, 12)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"daily": map[string]any{"time": days, "temperature_2m_max": hi, "temperature_2m_min": lo, "precipitation_sum": rain, "precipitation_probability_max": chance, "et0_fao_evapotranspiration": et, "wind_speed_10m_max": wind}})
	}))
	t.Cleanup(srv.Close)
	return weather.New(srv.URL, 2*time.Second)
}

func TestColdSpellIsAnnouncedToWhoeverHasNotHeard(t *testing.T) {
	var calls atomic.Int32
	m, svc := gardenEnv(t, nil, coldSpell(t, &calls), garden.Limits{})
	addPlant(t, m, "Basil")
	ctx := context.Background()
	alerts := func() (n int) {
		t.Helper()
		if err := svc.Sense(ctx); err != nil {
			t.Fatal(err)
		}
		if err := m.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE dedup_key LIKE 'garden|FROST|%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := alerts(); n != 1 {
		t.Fatalf("a garden set up mid cold spell heard %d frost alerts, want 1", n)
	}
	rekey := func(age string) {
		t.Helper()
		if _, err := m.pool.Exec(ctx, `UPDATE notifications SET dedup_key='garden|FROST|earlier',created_at=now()-$1::interval WHERE dedup_key LIKE 'garden|FROST|%'`, age); err != nil {
			t.Fatal(err)
		}
	}
	rekey("2 days")
	if n := alerts(); n != 1 {
		t.Fatalf("told two days ago, yet alerted again: %d", n)
	}
	rekey("4 days")
	if n := alerts(); n != 2 {
		t.Fatalf("told four days ago, the spell deserves a reminder: %d", n)
	}
}

func TestSavingAPlaceFetchesItsForecastOnce(t *testing.T) {
	var calls atomic.Int32
	m, svc := gardenEnv(t, nil, coldSpell(t, &calls), garden.Limits{})
	ctx := context.Background()
	queue, err := platform.NewInsertOnlyRiverClient(m.pool)
	if err != nil {
		t.Fatal(err)
	}
	wsID, _ := m.wsID.Value()
	place := func(lat string, want int) {
		t.Helper()
		if _, err := m.pool.Exec(ctx, `UPDATE workspace SET latitude=$2::numeric WHERE id=$1`, m.wsID, lat); err != nil {
			t.Fatal(err)
		}
		if err := svc.ForecastSoon(ctx, queue, m.wsID); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := m.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='garden.forecast' AND state='available'`).Scan(&n); err != nil || n != want {
			t.Fatalf("queued %d, want %d: %v", n, want, err)
		}
	}
	place("32.78", 1)
	place("32.78", 1)
	place("33.10", 2)
	if _, err := m.pool.Exec(ctx, `UPDATE river_job SET state='completed',finalized_at=now() WHERE kind='garden.forecast'`); err != nil {
		t.Fatal(err)
	}
	place("32.78", 1) // moving back is news again

	work := func() {
		t.Helper()
		w := &garden.ForecastWorker{Svc: svc}
		if err := w.Work(ctx, &river.Job[garden.ForecastArgs]{Args: garden.ForecastArgs{WorkspaceID: wsID.(string)}}); err != nil {
			t.Fatal(err)
		}
	}
	work()
	work()
	if calls.Load() != 1 {
		t.Fatalf("a fresh forecast was fetched %d times", calls.Load())
	}
	if _, err := m.pool.Exec(ctx, `UPDATE workspace SET latitude=40 WHERE id=$1`, m.wsID); err != nil {
		t.Fatal(err)
	}
	work()
	if calls.Load() != 2 {
		t.Fatal("a new place kept the old forecast")
	}
	w := m.must(t, "gardenWatch", `query{gardenWatch{timezone weatherState}}`, nil)
	if w["weatherState"] != "READY" || w["timezone"] != "America/Chicago" {
		t.Fatal(w)
	}
}

func TestLocationMutationsQueueTheForecast(t *testing.T) {
	var calls atomic.Int32
	m, _ := gardenEnv(t, nil, coldSpell(t, &calls), garden.Limits{})
	queued := func() (out string) {
		t.Helper()
		if err := m.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(args::text,' ' ORDER BY id),'') FROM river_job WHERE kind='garden.forecast'`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var rev int
	if err := m.pool.QueryRow(t.Context(), `SELECT settings_revision FROM workspace WHERE id=$1`, m.wsID).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	m.must(t, "updateWorkspace", updateWorkspaceMutation, map[string]any{"input": map[string]any{"expectedRevision": rev, "displayName": "Home"}})
	if q := queued(); q != "" {
		t.Fatal("renaming the garden asked for weather", q)
	}
	m.must(t, "updateWorkspace", updateWorkspaceMutation, map[string]any{"input": map[string]any{"expectedRevision": rev + 1, "location": map[string]any{"latitude": "47.60", "longitude": "-122.33"}}})
	if q := queued(); !strings.Contains(q, "47.6000,-122.3300") {
		t.Fatal(q)
	}
	m.must(t, "saveGardenKnowledgeSettings", `mutation($i:SaveGardenKnowledgeSettingsInput!){saveGardenKnowledgeSettings(input:$i){settings{revision} problems{message}}}`, map[string]any{"i": map[string]any{
		"country": "US", "region": "Texas", "place": "Dallas", "timezone": "America/Chicago", "latitude": "32.78", "longitude": "-96.80", "enabled": false, "expectedRevision": 0}})
	if q := queued(); !strings.Contains(q, "32.7800,-96.8000") {
		t.Fatal(q)
	}
}
