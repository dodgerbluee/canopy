package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/aiconnection"
	"canopy/server/internal/care/weather"
	"canopy/server/internal/garden"
	"canopy/server/internal/identity"
	"canopy/server/internal/insights"
	"canopy/server/internal/platform"
	httpx "canopy/server/internal/transport/http"
)

// scriptedAI answers from a function, so tests can inspect what was sent.
type scriptedAI struct {
	local bool
	reply func(insights.ChatRequest) (string, error)
	calls atomic.Int32
}

func (s *scriptedAI) ChatStatus(context.Context, pgtype.UUID, string) insights.ChatStatus {
	return insights.ChatStatus{Available: true, Local: s.local, Model: "Qwen4-35B-A3B"}
}
func (s *scriptedAI) Chat(_ context.Context, r insights.ChatRequest) (insights.AnalyzeOutput, error) {
	s.calls.Add(1)
	v, err := s.reply(r)
	return insights.AnalyzeOutput{Raw: json.RawMessage(v), Model: "Qwen4-35B-A3B"}, err
}

func gardenEnv(t *testing.T, ai garden.Chatter, w *weather.Client, limits garden.Limits) (*mediaEnv, *garden.Service) {
	t.Helper()
	m := newMediaEnv(t, 0)
	manager := aiTestManager(t, m, map[string]aiconnection.Config{})
	log := slog.New(slog.DiscardHandler)
	svc := garden.New(m.pool, log, manager.Vault, w, ai, limits)
	cfg := identity.DefaultSessionConfig(false, false)
	sm := identity.NewSessionManager(m.q, platform.UUIDv4{}, platform.SystemClock{}, cfg)
	owners := identity.NewOwnerService(m.q, sm, identity.NewPasswordHasher(identity.Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1}), platform.UUIDv4{}, log)
	auth := httpx.NewAuth(owners, sm, identity.NewLoginLimiter(10), cfg, log)
	mux := http.NewServeMux()
	auth.Register(mux)
	root := NewResolverFromPool(m.pool, log)
	root.AIConnections, root.Garden = manager, svc
	queue, err := platform.NewInsertOnlyRiverClient(m.pool)
	if err != nil {
		t.Fatal(err)
	}
	root.Coll.Queue = queue
	mux.Handle("POST /api/graphql", auth.RequirePrincipal(NewHandler(root, DefaultLimits(), log).ServeHTTP))
	mux.HandleFunc("POST /api/ingest/ecowitt/{token}", svc.EcowittHandler())
	mux.HandleFunc("GET /api/garden/summary", svc.SummaryHandler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m.srv = srv
	m.login()
	if _, err := m.pool.Exec(context.Background(), `UPDATE workspace SET latitude=32.78,longitude=-96.8,timezone='America/Chicago',location_label='Test garden' WHERE id=$1`, m.wsID); err != nil {
		t.Fatal(err)
	}
	return m, svc
}
func (m *mediaEnv) must(t *testing.T, field, query string, vars map[string]any) map[string]any {
	t.Helper()
	r := m.gql(query, vars)
	if len(r.Errors) > 0 {
		t.Fatalf("%s: %s", field, r.Raw)
	}
	return dataOf(t, r, field)
}
func addPlant(t *testing.T, m *mediaEnv, name string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := m.pool.Exec(context.Background(), `INSERT INTO plants(id,workspace_id,name,type,category) VALUES($1,$2,$3,'INDIVIDUAL','FIG')`, id, m.wsID, name); err != nil {
		t.Fatal(err)
	}
	return id
}
func addPhoto(t *testing.T, m *mediaEnv, plant string, at time.Time) string {
	t.Helper()
	asset, photo := uuid.NewString(), uuid.NewString()
	ctx := context.Background()
	if _, err := m.pool.Exec(ctx, `INSERT INTO assets(id,workspace_id,purpose,state,byte_count,sha256,storage_key) VALUES($1,$2,'PHOTO','READY',10,$3,$4)`, asset, m.wsID, strings.Repeat("a", 64), "k/"+asset); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool.Exec(ctx, `INSERT INTO plant_photos(id,workspace_id,plant_id,asset_id,date_source,viewpoint,created_at) VALUES($1,$2,$3,$4,'UPLOAD_FALLBACK','OTHER',$5)`, photo, m.wsID, plant, asset, at); err != nil {
		t.Fatal(err)
	}
	return photo
}

const haToken = "fixture-long-lived-token"

func fakeHA(t *testing.T, state *atomic.Value) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+haToken {
			w.WriteHeader(401)
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("Canopy must only read from Home Assistant, got %s", r.Method)
		}
		now := time.Now().UTC()
		if strings.HasPrefix(r.URL.Path, "/api/history/period/") {
			rows := []map[string]any{}
			for h := 72; h > 0; h -= 2 {
				row := map[string]any{"state": fmt.Sprintf("%d", 20+h/2), "last_changed": now.Add(-time.Duration(h) * time.Hour).Format(time.RFC3339Nano)}
				if len(rows) == 0 {
					row["entity_id"] = "sensor.gw2000_soil_moisture_1"
				}
				rows = append(rows, row)
			}
			rows = append(rows, map[string]any{"state": "unavailable", "last_changed": now.Add(-time.Hour).Format(time.RFC3339Nano)})
			_ = json.NewEncoder(w).Encode([]any{rows})
			return
		}
		attr := func(name, class, unit string) map[string]string {
			return map[string]string{"friendly_name": name, "device_class": class, "unit_of_measurement": unit}
		}
		// Home Assistant caches each state's JSON until the value changes, so a
		// steady probe that reports every minute still shows an old time.
		steady := now.Add(-9 * time.Hour).Format(time.RFC3339Nano)
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"entity_id": "sensor.gw2000_soil_moisture_1", "state": state.Load(), "last_changed": steady, "last_updated": steady, "last_reported": steady, "attributes": attr("Tomato bed WH51", "moisture", "%")},
			{"entity_id": "sensor.gw2000_soil_battery_1", "state": "90", "last_updated": now.Format(time.RFC3339Nano), "attributes": attr("Soil battery 1", "battery", "%")},
			{"entity_id": "sensor.living_room_humidity", "state": "44", "last_updated": now.Format(time.RFC3339Nano), "attributes": attr("Living room", "humidity", "%")},
			{"entity_id": "binary_sensor.leak", "state": "off", "last_updated": now.Format(time.RFC3339Nano), "attributes": attr("Leak", "moisture", "")},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

const watchQuery = `query{gardenWatch{today weatherState season days{day forecast rainMm} signals{key kind severity title detail plantIds sensorId} watering{plantId state reason} sensors{id name state moisturePct changePerDay plantId revision} brief{headline lookouts{title action severity signalKeys plantIds} trends{text signalKeys}} briefPending briefError photoChecks{id plantId verdict state headline dismissed error compared} settings{photoChecksActive dailyBriefActive alerts units revision}}}`

func TestHomeAssistantSoilJourney(t *testing.T) {
	state := &atomic.Value{}
	state.Store("19.5")
	ha := fakeHA(t, state)
	m, svc := gardenEnv(t, nil, nil, garden.Limits{})
	ctx := context.Background()
	save := `mutation($i:SaveHomeAssistantInput!){saveHomeAssistant(input:$i){sensors{entityId name moisturePct added} problems{code field message}}}`

	bad := m.must(t, "saveHomeAssistant", save, map[string]any{"i": map[string]any{"baseUrl": ha.URL, "token": "wrong", "enabled": true, "expectedRevision": 0}})
	if p := bad["problems"].([]any); len(p) != 1 || p[0].(map[string]any)["field"] != "token" {
		t.Fatalf("a rejected token must say so: %v", bad)
	}
	good := m.must(t, "saveHomeAssistant", save, map[string]any{"i": map[string]any{"baseUrl": ha.URL + "/", "token": haToken, "enabled": true, "expectedRevision": 0}})
	found := good["sensors"].([]any)
	if len(good["problems"].([]any)) != 0 || len(found) != 1 || found[0].(map[string]any)["name"] != "Tomato bed WH51" {
		t.Fatalf("only the soil probe should be offered: %v", good)
	}
	// Moving to another address must not forward the saved token.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("saved token sent to a new address")
	}))
	defer other.Close()
	moved := m.must(t, "saveHomeAssistant", save, map[string]any{"i": map[string]any{"baseUrl": other.URL, "enabled": true, "expectedRevision": 1}})
	if len(moved["problems"].([]any)) != 1 {
		t.Fatalf("expected a problem: %v", moved)
	}

	if r := m.must(t, "addSoilSensors", `mutation{addSoilSensors(entityIds:["sensor.gw2000_soil_moisture_1"]){ok problems{message}}}`, nil); r["ok"] != true {
		t.Fatal(r)
	}
	plant := addPlant(t, m, "Cherokee Purple")
	sensor := m.must(t, "gardenWatch", watchQuery, nil)["sensors"].([]any)[0].(map[string]any)
	if sensor["moisturePct"] != 19.5 || sensor["state"] == "OFFLINE" {
		t.Fatalf("live value: %v", sensor)
	}
	if d, ok := sensor["changePerDay"].(float64); !ok || d > -5 {
		t.Fatalf("backfilled history should show drying, got %v", sensor["changePerDay"])
	}
	place := `mutation($i:SaveSoilSensorInput!){saveSoilSensor(input:$i){ok problems{code message currentRevision}}}`
	in := map[string]any{"id": sensor["id"], "name": "Tomato", "plantId": plant, "dryBelow": 30, "wetAbove": 65, "expectedRevision": sensor["revision"]}
	if r := m.must(t, "saveSoilSensor", place, map[string]any{"i": in}); r["ok"] != true {
		t.Fatal(r)
	}
	if r := m.must(t, "saveSoilSensor", place, map[string]any{"i": in}); r["ok"] != false {
		t.Fatal("a stale revision must conflict")
	}
	w := m.must(t, "gardenWatch", watchQuery, nil)
	if o := w["watering"].([]any)[0].(map[string]any); o["state"] != "WATER" || o["plantId"] != plant {
		t.Fatalf("dry probe must drive the plant's outlook: %v", o)
	}
	// Home Assistant can read the advice back with its own key.
	key := m.must(t, "rotateSensorToken", `mutation{rotateSensorToken(kind:HOME_ASSISTANT){token problems{message}}}`, nil)["token"].(string)
	req, _ := http.NewRequest("GET", m.srv.URL+"/api/garden/summary", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var sum struct {
		Attention, Urgent int
		Top               string
		WaterCount        int `json:"water_count"`
		Water             []string
	}
	err = json.NewDecoder(res.Body).Decode(&sum)
	_ = res.Body.Close()
	if err != nil || sum.Urgent != 1 || sum.Attention < 1 || sum.WaterCount != 1 || sum.Water[0] != "Cherokee Purple" || !strings.Contains(sum.Top, "dry") {
		t.Fatalf("summary: %+v %v", sum, err)
	}
	// 90% on the paired battery entity is stored and is no reason to warn.
	var pct *int
	if err := m.pool.QueryRow(ctx, `SELECT battery_pct FROM soil_sensors`).Scan(&pct); err != nil || pct == nil || *pct != 90 {
		t.Fatal("battery entity not matched", pct, err)
	}
	// Watering quiets the alarm until the probe can follow.
	if _, err := m.pool.Exec(ctx, `INSERT INTO activities(id,workspace_id,plant_id,kind,occurred_at,timezone) VALUES(gen_random_uuid(),$1,$2,'WATER',now(),'UTC')`, m.wsID, plant); err != nil {
		t.Fatal(err)
	}
	w = m.must(t, "gardenWatch", watchQuery, nil)
	if o := w["watering"].([]any)[0].(map[string]any); o["state"] != "WATERED" || strings.Contains(fmt.Sprint(w["signals"]), "SOIL_DRY") {
		t.Fatalf("just watered: %v %v", o, w["signals"])
	}
	// "unavailable" is a gap, never a zero.
	var before, after int
	count := func(v *int) {
		if err := m.pool.QueryRow(ctx, `SELECT count(*) FROM soil_readings`).Scan(v); err != nil {
			t.Fatal(err)
		}
	}
	count(&before)
	state.Store("unavailable")
	src, err := svc.Q.EnabledHomeAssistantSources(ctx)
	if err != nil || len(src) != 1 {
		t.Fatal(err, len(src))
	}
	if err := svc.SyncHomeAssistant(ctx, src[0]); err != nil {
		t.Fatal(err)
	}
	if count(&after); after != before {
		t.Fatalf("unavailable stored a reading: %d -> %d", before, after)
	}
	// Nothing in the API or the export returns the secret.
	raw := m.gql(`query{sensorSources{kind baseUrl hasCredential hasToken lastError}}`, nil).Raw
	if strings.Contains(raw, haToken) || !strings.Contains(raw, `"hasCredential":true`) {
		t.Fatal(raw)
	}
	rows, err := svc.Q.ExportSensorSources(ctx, src[0].WorkspaceID)
	if err != nil || len(rows) != 1 || strings.Contains(string(rows[0]), "ciphertext") || strings.Contains(string(rows[0]), "token") {
		t.Fatalf("export leaks credential fields: %s %v", rows, err)
	}
}

func TestEcowittGatewayUploadAndSummary(t *testing.T) {
	m, _ := gardenEnv(t, nil, nil, garden.Limits{})
	rotate := `mutation($k:SensorSourceKind!){rotateSensorToken(kind:$k){token problems{message}}}`
	token := m.must(t, "rotateSensorToken", rotate, map[string]any{"k": "ECOWITT"})["token"].(string)
	post := func(tok string, body url.Values) int {
		r, err := http.PostForm(m.srv.URL+"/api/ingest/ecowitt/"+tok, body)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		return r.StatusCode
	}
	form := url.Values{"PASSKEY": {"SECRETPASSKEY"}, "stationtype": {"GW2000A"}, "soilmoisture1": {"41"}, "soilbatt1": {"1.1"}, "soilmoisture2": {"not a number"}, "soilmoisture99": {"50"}, "tempf": {"71"}}
	if c := post(strings.Repeat("0", 32), form); c != 404 {
		t.Fatalf("unknown token: %d", c)
	}
	if c := post(token, form); c != 200 {
		t.Fatalf("upload: %d", c)
	}
	w := m.must(t, "gardenWatch", watchQuery, nil)
	sensors := w["sensors"].([]any)
	if len(sensors) != 1 || sensors[0].(map[string]any)["moisturePct"] != 41.0 {
		t.Fatalf("one valid channel expected: %v", sensors)
	}
	if !strings.Contains(fmt.Sprint(w["signals"]), "SENSOR_BATTERY") {
		t.Fatalf("1.1 V should warn: %v", w["signals"])
	}
	var leaked bool
	if err := m.pool.QueryRow(context.Background(), `SELECT EXISTS(SELECT 1 FROM sensor_sources s WHERE to_jsonb(s)::text LIKE '%SECRETPASSKEY%' OR to_jsonb(s)::text LIKE '%'||$1||'%')`, token).Scan(&leaked); err != nil || leaked {
		t.Fatal("passkey or raw token stored", err)
	}
	// A removed channel stays away while the gateway keeps sending it.
	remove := `mutation($i:ID!){removeSoilSensor(id:$i){ok problems{message}}}`
	if r := m.must(t, "removeSoilSensor", remove, map[string]any{"i": sensors[0].(map[string]any)["id"]}); r["ok"] != true {
		t.Fatal(r)
	}
	form.Set("soilmoisture3", "33")
	if c := post(token, form); c != 200 {
		t.Fatalf("upload with a removed channel: %d", c)
	}
	seen := func() string {
		names := []string{}
		for _, s := range m.must(t, "gardenWatch", watchQuery, nil)["sensors"].([]any) {
			names = append(names, s.(map[string]any)["name"].(string))
		}
		return strings.Join(names, ",")
	}
	if got := seen(); got != "Soil sensor 3" {
		t.Fatalf("removed channel came back: %s", got)
	}
	if raw := m.gql(`{sensorSources{removedChannels}}`, nil).Raw; !strings.Contains(raw, `["soilmoisture1"]`) {
		t.Fatal(raw)
	}
	restore := `mutation($c:String!){restoreSoilChannel(channel:$c){ok problems{code}}}`
	if r := m.must(t, "restoreSoilChannel", restore, map[string]any{"c": "soilmoisture1"}); r["ok"] != true {
		t.Fatal(r)
	}
	if r := m.must(t, "restoreSoilChannel", restore, map[string]any{"c": "soilmoisture1"}); r["ok"] != false {
		t.Fatal("nothing left to restore")
	}
	if post(token, form); seen() != "Soil sensor 1,Soil sensor 3" {
		t.Fatalf("restored channel missing: %s", seen())
	}
	second := m.must(t, "rotateSensorToken", rotate, map[string]any{"k": "ECOWITT"})["token"].(string)
	if post(token, form) != 404 || post(second, form) != 200 {
		t.Fatal("rotation must retire the old address")
	}
	// The gateway's token cannot read the garden.
	req, _ := http.NewRequest("GET", m.srv.URL+"/api/garden/summary", nil)
	req.Header.Set("Authorization", "Bearer "+second)
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode != 401 {
		t.Fatal("ingest token must not read", err)
	}
	_ = r.Body.Close()
}

func outlookFixture(t *testing.T) *weather.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		z, _ := time.LoadLocation("America/Chicago")
		today := time.Now().In(z)
		var days []string
		var hi, lo, rain, chance, et, wind []float64
		for i := -7; i < 7; i++ {
			days = append(days, today.AddDate(0, 0, i).Format(time.DateOnly))
			low := 10.0
			if i == 1 {
				low = -4
			}
			hi, lo, rain, chance, et, wind = append(hi, 22), append(lo, low), append(rain, 0), append(chance, 5), append(et, 4), append(wind, 12)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"daily": map[string]any{"time": days, "temperature_2m_max": hi, "temperature_2m_min": lo, "precipitation_sum": rain, "precipitation_probability_max": chance, "et0_fao_evapotranspiration": et, "wind_speed_10m_max": wind}})
	}))
	t.Cleanup(srv.Close)
	return weather.New(srv.URL, 2*time.Second)
}

func TestWeatherOutlookAlertsOnce(t *testing.T) {
	m, svc := gardenEnv(t, nil, outlookFixture(t), garden.Limits{})
	addPlant(t, m, "Basil")
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := svc.Sense(ctx); err != nil {
			t.Fatal(err)
		}
	}
	w := m.must(t, "gardenWatch", watchQuery, nil)
	if w["weatherState"] != "READY" || len(w["days"].([]any)) != 14 {
		t.Fatalf("outlook: %v %d", w["weatherState"], len(w["days"].([]any)))
	}
	var n int
	if err := m.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE ref_kind='GARDEN_WATCH' AND dedup_key LIKE 'garden|FROST|%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("hard frost should alert exactly once, got %d %v", n, err)
	}
}

func TestGardenLinesAndPlantNeeds(t *testing.T) {
	m, svc := gardenEnv(t, nil, outlookFixture(t), garden.Limits{})
	plant := addPlant(t, m, "Fig")
	if err := svc.Sense(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := `query{gardenWatch{signals{kind severity} watering{plantId waterNeed waterNeedChoice frostTender frostTenderChoice settingsRevision} settings{frostC heatC windKmh units revision}}}`
	read := func() (map[string]any, map[string]any) {
		w := m.must(t, "gardenWatch", q, nil)
		return w, w["watering"].([]any)[0].(map[string]any)
	}
	w, o := read()
	if o["waterNeed"] != "MEDIUM" || o["waterNeedChoice"] != nil || o["frostTender"] != nil || w["settings"].(map[string]any)["frostC"] != 2.0 {
		t.Fatal(w)
	}
	savePlant := `mutation($i:SavePlantWatchInput!){savePlantWatch(input:$i){ok problems{code message}}}`
	in := map[string]any{"i": map[string]any{"plantId": plant, "waterNeed": "HIGH", "frostTender": false, "expectedRevision": 0}}
	if r := m.must(t, "savePlantWatch", savePlant, in); r["ok"] != true {
		t.Fatal(r)
	}
	if _, o = read(); o["waterNeed"] != "HIGH" || o["frostTender"] != false || o["settingsRevision"] != 1.0 {
		t.Fatal(o)
	}
	if r := m.must(t, "savePlantWatch", savePlant, in); r["ok"] != false || !strings.Contains(fmt.Sprint(r["problems"]), "CONFLICT") {
		t.Fatal("stale plant settings accepted", r)
	}
	stranger := map[string]any{"i": map[string]any{"plantId": uuid.NewString(), "waterNeed": "LOW", "expectedRevision": 0}}
	if r := m.must(t, "savePlantWatch", savePlant, stranger); r["ok"] != false {
		t.Fatal(r)
	}
	save := `mutation($i:SaveWatchSettingsInput!){saveWatchSettings(input:$i){settings{frostC heatC} problems{field message}}}`
	if r := m.must(t, "saveWatchSettings", save, map[string]any{"i": map[string]any{"alerts": true, "units": "METRIC", "frostC": -5, "expectedRevision": 0}}); len(r["problems"].([]any)) != 0 || r["settings"].(map[string]any)["frostC"] != -5.0 || r["settings"].(map[string]any)["heatC"] != 35.0 {
		t.Fatal(r)
	}
	if w, _ = read(); strings.Contains(fmt.Sprint(w["signals"]), "FROST") {
		t.Fatal("-4 warned a garden whose line is -5", w["signals"])
	}
	if r := m.must(t, "saveWatchSettings", save, map[string]any{"i": map[string]any{"alerts": true, "units": "METRIC", "frostC": 40, "expectedRevision": 1}}); len(r["problems"].([]any)) != 1 {
		t.Fatal(r)
	}
}

func TestPhotoCheckHearsTheStorySoFar(t *testing.T) {
	last := ""
	ai := &scriptedAI{local: true, reply: func(r insights.ChatRequest) (string, error) {
		if r.Feature != aiconnection.Vision {
			return `{"headline":"h","summary":"s","lookouts":[],"trends":[]}`, nil
		}
		last = r.Prompt
		return `{"verdict":"WATCH","headline":"Spots on the oldest leaf","observations":["Brown spots"],"changes":[],"lookouts":[],"nextStep":""}`, nil
	}}
	m, svc := gardenEnv(t, ai, nil, garden.Limits{})
	ctx := context.Background()
	plant := addPlant(t, m, "Fig")
	first := addPhoto(t, m, plant, time.Now().Add(-20*time.Hour))
	if err := svc.Think(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(last, "earlierFindings") {
		t.Fatal("a first photo has no history", last)
	}
	if _, err := m.pool.Exec(ctx, `UPDATE photo_checks SET dismissed_at=now() WHERE photo_id=$1`, first); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool.Exec(ctx, `INSERT INTO activities(id,workspace_id,plant_id,kind,occurred_at,timezone,note) VALUES(gen_random_uuid(),$1,$2,'NOTE',now(),'UTC','Removed the spotted leaf')`, m.wsID, plant); err != nil {
		t.Fatal(err)
	}
	next := addPhoto(t, m, plant, time.Now())
	if _, err := m.pool.Exec(ctx, `UPDATE plant_photos SET caption='Is this spreading?' WHERE id=$1`, next); err != nil {
		t.Fatal(err)
	}
	if err := svc.Think(ctx); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"earlierFindings", "Spots on the oldest leaf", `"gardenerHandled":true`, "Removed the spotted leaf", "Is this spreading?"} {
		if !strings.Contains(last, want) {
			t.Errorf("the check was not told %q: %s", want, last)
		}
	}
}

func TestPhotoChecksAndBriefStayInsideTheEvidence(t *testing.T) {
	var plant string
	ai := &scriptedAI{local: true}
	var prompts []string
	firstBrief := true
	ai.reply = func(r insights.ChatRequest) (string, error) {
		prompts = append(prompts, r.Prompt)
		if r.Feature == aiconnection.Vision {
			return `{"verdict":"ACT","headline":"Lower leaves have ragged holes","observations":["Holes on two lower leaves"],"changes":["Leaves look fuller than before"],"lookouts":[{"text":"Caterpillars feeding overnight","confidence":"medium"}],"nextStep":"Check leaf undersides at dusk"}`, nil
		}
		if firstBrief {
			firstBrief = false
			return `not json`, &insights.ProviderError{Class: insights.ClassInvalidOutput, Err: errors.New("no JSON")}
		}
		var ev struct {
			Signals []struct{ Key string } `json:"signals"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(r.Prompt, "Evidence JSON:\n")), &ev); err != nil {
			return "", err
		}
		photo := ""
		for _, s := range ev.Signals {
			if strings.HasPrefix(s.Key, "photo:") {
				photo = s.Key
			}
		}
		return fmt.Sprintf(`{"headline":"Look under the tomato leaves","summary":"One plant needs you today.","lookouts":[
		 {"title":"Holes in leaves","why":"The new photo shows damage","action":"Check at dusk","severity":"ACT","signals":[%q],"plantIds":[%q,"made-up"]},
		 {"title":"Hail tomorrow","why":"invented","action":"Panic","severity":"ACT","signals":["hail:1"],"plantIds":[]},
		 {"title":"Dry week","why":"Little rain","action":"Check soil","severity":"ACT","signals":["weather"],"plantIds":[]}],
		 "trends":[{"text":"Unsupported claim","signals":[]}]}`, photo, plant), nil
	}
	m, svc := gardenEnv(t, ai, outlookFixture(t), garden.Limits{})
	ctx := context.Background()
	if err := svc.Sense(ctx); err != nil {
		t.Fatal(err)
	}
	plant = addPlant(t, m, "Cherokee Purple")
	addPhoto(t, m, plant, time.Now().AddDate(0, 0, -10)) // old: context only
	fresh := addPhoto(t, m, plant, time.Now())
	if r := m.must(t, "requestGardenBrief", `mutation{requestGardenBrief{ok problems{message}}}`, nil); r["ok"] != true {
		t.Fatal(r)
	}
	for i := 0; i < 2; i++ { // the second pass must find nothing left to do
		if err := svc.Think(ctx); err != nil {
			t.Fatal(err)
		}
	}
	w := m.must(t, "gardenWatch", watchQuery, nil)
	checks := w["photoChecks"].([]any)
	if len(checks) != 1 {
		t.Fatalf("only the fresh photo is checked: %v", checks)
	}
	c := checks[0].(map[string]any)
	if c["verdict"] != "ACT" || c["compared"] != true || c["plantId"] != plant {
		t.Fatal(c)
	}
	b, ok := w["brief"].(map[string]any)
	if !ok {
		t.Fatalf("no brief: pending=%v error=%v", w["briefPending"], w["briefError"])
	}
	items := b["lookouts"].([]any)
	if len(b["trends"].([]any)) != 0 || strings.Contains(fmt.Sprint(items), "Hail") {
		t.Fatalf("uncited items must be dropped: %v", b)
	}
	// The model's two real items, and the urgent weather it left out.
	byTitle := map[string]map[string]any{}
	for _, i := range items {
		byTitle[i.(map[string]any)["title"].(string)] = i.(map[string]any)
	}
	if len(items) != 3 || byTitle["Holes in leaves"]["action"] != "Check at dusk" {
		t.Fatalf("want two cited items and the missed alarm: %v", b)
	}
	if first := byTitle["Holes in leaves"]; len(first["plantIds"].([]any)) != 1 || first["severity"] != "ACT" {
		t.Fatalf("invented plant kept or severity lost: %v", first)
	}
	if byTitle["Dry week"]["severity"] != "INFO" {
		t.Fatalf("severity must not exceed its evidence: %v", items)
	}
	if strings.Contains(strings.Join(prompts, ""), haToken) {
		t.Fatal("credential in prompt")
	}
	var alerts int
	_ = m.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE ref_kind='GARDEN_WATCH' AND dedup_key LIKE 'garden|photo|%'`).Scan(&alerts)
	if alerts != 1 {
		t.Fatalf("one alert for an urgent photo, got %d", alerts)
	}
	calls := ai.calls.Load()
	var recorded int32
	_ = m.pool.QueryRow(ctx, `SELECT count(*) FROM garden_ai_calls`).Scan(&recorded)
	if recorded != calls {
		t.Fatalf("every call including repairs must be counted: %d of %d", recorded, calls)
	}
	if r := m.must(t, "dismissPhotoCheck", `mutation($i:ID!){dismissPhotoCheck(id:$i){ok problems{message}}}`, map[string]any{"i": c["id"]}); r["ok"] != true {
		t.Fatal(r)
	}
	if strings.Contains(fmt.Sprint(m.must(t, "gardenWatch", watchQuery, nil)["signals"]), "PHOTO") {
		t.Fatal("dismissed finding still signals")
	}
	if r := m.must(t, "requestPhotoCheck", `mutation($i:ID!){requestPhotoCheck(photoId:$i){ok problems{message}}}`, map[string]any{"i": fresh}); r["ok"] != true {
		t.Fatal(r)
	}
}

func TestHostedModelsWaitForConsentAndRespectCeiling(t *testing.T) {
	ai := &scriptedAI{local: false, reply: func(insights.ChatRequest) (string, error) {
		return `{"answer":"Water the basil.","sources":["nope"],"plantIds":[]}`, nil
	}}
	m, svc := gardenEnv(t, ai, nil, garden.Limits{AttemptCostMicroUSD: 10, MonthCeilingMicroUSD: 15})
	addPhoto(t, m, addPlant(t, m, "Basil"), time.Now())
	if err := svc.Think(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ai.calls.Load() != 0 {
		t.Fatal("a hosted model ran without the owner turning it on")
	}
	ask := `mutation{chatGarden(question:"What today?",history:[{mine:true,text:"hi"}]){answer sources{key} problems{code}}}`
	if r := m.must(t, "chatGarden", ask, nil); r["answer"] != "Water the basil." || len(r["sources"].([]any)) != 0 {
		t.Fatalf("unknown sources must be dropped: %v", r)
	}
	r := m.must(t, "chatGarden", ask, nil)
	if p := r["problems"].([]any); len(p) != 1 || p[0].(map[string]any)["code"] != "RATE_LIMITED" || ai.calls.Load() != 1 {
		t.Fatalf("second hosted call exceeds the ceiling: %v", r)
	}
}

func TestDiscoverModelsPrefersQwen4(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"llama-3"},{"id":"qwen3-vl"},{"id":"Qwen/Qwen4-35B-A3B"}]}`)
	}))
	defer srv.Close()
	m, _ := gardenEnv(t, nil, nil, garden.Limits{})
	r := m.must(t, "discoverAIModels", `mutation($i:SaveAIConnectionInput!){discoverAIModels(input:$i){models problems{message}}}`, map[string]any{"i": map[string]any{
		"id": uuid.NewString(), "name": "", "protocol": "OPENAI_COMPATIBLE", "endpoint": srv.URL + "/v1", "model": "", "deploymentLocal": true, "supportsVision": true, "externalConsent": false, "reasoningEffort": "", "tokenLimitField": "MAX_TOKENS", "expectedRevision": 0}})
	if v := r["models"].([]any); len(v) != 3 || v[0] != "Qwen/Qwen4-35B-A3B" {
		t.Fatal(r)
	}
}

func TestAskAboutOnePhoto(t *testing.T) {
	var got insights.ChatRequest
	ai := &scriptedAI{local: false, reply: func(r insights.ChatRequest) (string, error) {
		got = r
		return `{"answer":"Two lower leaves are yellow."}`, nil
	}}
	m, _ := gardenEnv(t, ai, nil, garden.Limits{AttemptCostMicroUSD: 10, MonthCeilingMicroUSD: 15})
	fig := addPlant(t, m, "Alma Fig")
	addPlant(t, m, "Hidden Basil")
	photo := addPhoto(t, m, fig, time.Now())
	ask := `mutation($p:ID){chatGarden(question:"What is wrong?",history:[{mine:true,text:"earlier"}],photoId:$p){answer sources{key text} plantIds problems{code}}}`
	if r := m.must(t, "chatGarden", ask, map[string]any{"p": uuid.NewString()}); ai.calls.Load() != 0 || r["problems"].([]any)[0].(map[string]any)["code"] != "NOT_FOUND" {
		t.Fatalf("unknown photo: %v", r)
	}
	ctx := context.Background()
	if _, err := m.pool.Exec(ctx, `UPDATE plant_photos SET deleted_at=now() WHERE id=$1`, photo); err != nil {
		t.Fatal(err)
	}
	m.must(t, "chatGarden", ask, map[string]any{"p": photo})
	if ai.calls.Load() != 0 {
		t.Fatal("a removed photo was sent")
	}
	if _, err := m.pool.Exec(ctx, `UPDATE plant_photos SET deleted_at=NULL WHERE id=$1`, photo); err != nil {
		t.Fatal(err)
	}
	r := m.must(t, "chatGarden", ask, map[string]any{"p": photo})
	if r["answer"] != "Two lower leaves are yellow." || r["plantIds"].([]any)[0] != fig || !strings.Contains(fmt.Sprint(r["sources"]), "Alma Fig") {
		t.Fatal(r)
	}
	if len(got.PhotoAssets) != 1 || got.Feature != aiconnection.Vision || !strings.Contains(got.Prompt, "Alma Fig") || strings.Contains(got.Prompt, "Hidden Basil") {
		t.Fatalf("one photo and its own plant only: %+v", got)
	}
	r = m.must(t, "chatGarden", ask, map[string]any{"p": photo})
	if r["problems"].([]any)[0].(map[string]any)["code"] != "RATE_LIMITED" || ai.calls.Load() != 1 {
		t.Fatalf("photo questions share the ceiling: %v", r)
	}
}

func TestPhotoOfAnotherWorkspaceIsUnknown(t *testing.T) {
	m, svc := gardenEnv(t, nil, nil, garden.Limits{})
	photo := addPhoto(t, m, addPlant(t, m, "Fig"), time.Now())
	var id, other pgtype.UUID
	if id.Scan(photo) != nil || other.Scan(uuid.NewString()) != nil {
		t.Fatal("ids")
	}
	if _, err := svc.Q.ChatPhoto(context.Background(), dbgen.ChatPhotoParams{WorkspaceID: other, ID: id}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
}

func TestUnitsFollowTheGardenUntilChosen(t *testing.T) {
	m, svc := gardenEnv(t, nil, nil, garden.Limits{})
	ctx := context.Background()
	var ws pgtype.UUID
	if err := m.pool.QueryRow(ctx, `SELECT id FROM workspace WHERE id=$1`, m.wsID).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	for zone, metric := range map[string]bool{"America/Chicago": false, "Europe/Berlin": true, "America/Toronto": true, "Pacific/Honolulu": false} {
		if _, err := m.pool.Exec(ctx, `UPDATE workspace SET timezone=$2 WHERE id=$1`, m.wsID, zone); err != nil {
			t.Fatal(err)
		}
		if st, err := svc.Settings(ctx, ws); err != nil || st.Metric != metric {
			t.Errorf("%s: metric %v %v", zone, st.Metric, err)
		}
	}
	st, _ := svc.Settings(ctx, ws)
	st.Metric = false
	if _, err := svc.SaveSettings(ctx, ws, st); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool.Exec(ctx, `UPDATE workspace SET timezone='Europe/Berlin' WHERE id=$1`, m.wsID); err != nil {
		t.Fatal(err)
	}
	if st, _ = svc.Settings(ctx, ws); st.Metric {
		t.Fatal("a saved choice was overridden")
	}
}

func TestSummaryNeverCallsAnUnwatchedGardenQuiet(t *testing.T) {
	m, svc := gardenEnv(t, nil, nil, garden.Limits{})
	ctx := context.Background()
	if _, err := m.pool.Exec(ctx, `UPDATE workspace SET latitude=NULL,longitude=NULL,location_label=NULL WHERE id=$1`, m.wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pool.Exec(ctx, `INSERT INTO sensor_sources(id,workspace_id,kind,ingest_token_hash) VALUES(gen_random_uuid(),$1,'HOME_ASSISTANT',encode(sha256($2::bytea),'hex'))`, m.wsID, []byte(strings.Repeat("a", 32))); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/garden/summary", nil)
	req.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 32))
	w := httptest.NewRecorder()
	svc.SummaryHandler()(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Nothing checked yet") || !strings.Contains(w.Body.String(), `"check_count":0`) {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestBriefKnowsWhatWasWateredAfterIt(t *testing.T) {
	m, _ := gardenEnv(t, nil, nil, garden.Limits{})
	ctx := context.Background()
	before, after := addPlant(t, m, "Fig"), addPlant(t, m, "Lemon")
	if _, err := m.pool.Exec(ctx, `INSERT INTO garden_briefs(id,workspace_id,local_day,requested,state,result,created_at,finished_at) VALUES(gen_random_uuid(),$1,current_date,true,'READY','{"headline":"Water both","summary":"Dry."}',now()-interval '1 hour',now()-interval '1 hour')`, m.wsID); err != nil {
		t.Fatal(err)
	}
	for plant, ago := range map[string]string{before: "2 hours", after: "1 minute"} {
		if _, err := m.pool.Exec(ctx, `INSERT INTO activities(id,workspace_id,plant_id,kind,occurred_at,timezone,created_at) VALUES(gen_random_uuid(),$1,$2,'WATER',now()-$3::interval,'UTC',now()-$3::interval)`, m.wsID, plant, ago); err != nil {
			t.Fatal(err)
		}
	}
	b := m.must(t, "gardenWatch", `{gardenWatch{brief{wateredSince}}}`, nil)["brief"].(map[string]any)
	if got := b["wateredSince"].([]any); len(got) != 1 || got[0] != after {
		t.Fatal(got)
	}
}
