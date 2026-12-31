package garden

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/aiconnection"
	"canopy/server/internal/care/weather"
	"canopy/server/internal/insights"
	"canopy/server/internal/platform"
)

const (
	HomeAssistant = "HOME_ASSISTANT"
	Ecowitt       = "ECOWITT"
)

// Chatter is the AI seam. Tests supply a scripted one.
type Chatter interface {
	Chat(context.Context, insights.ChatRequest) (insights.AnalyzeOutput, error)
	ChatStatus(ctx context.Context, ws pgtype.UUID, feature string) insights.ChatStatus
}

// Limits keep background AI separate from the owner's hand-started runs.
type Limits struct {
	PhotoChecksPerDay, BriefsPerDay, ChatsPerDay int64
	AttemptCostMicroUSD                          int64
	MonthCeilingMicroUSD                         int64
	// CallTimeout is the longest one model call may take.
	CallTimeout time.Duration
}

type Service struct {
	Pool    *pgxpool.Pool
	Q       *dbgen.Queries
	Log     *slog.Logger
	Vault   *aiconnection.Vault
	Weather *weather.Client
	AI      Chatter
	Limits  Limits
	HA      *haClient
	Now     func() time.Time
	// Guidance supplies cited regional facts for this season; optional.
	Guidance   func(context.Context, pgtype.UUID) ([]Guide, error)
	ids        platform.UUIDv4
	discoverMu sync.Mutex
	discovers  map[string][]time.Time
	thinking   sync.Mutex
}

func New(pool *pgxpool.Pool, log *slog.Logger, vault *aiconnection.Vault, w *weather.Client, ai Chatter, l Limits) *Service {
	if l.PhotoChecksPerDay <= 0 {
		l.PhotoChecksPerDay = 40
	}
	if l.ChatsPerDay <= 0 {
		l.ChatsPerDay = 100
	}
	if l.CallTimeout <= 0 {
		l.CallTimeout = 150 * time.Second
	}
	if l.BriefsPerDay <= 0 {
		l.BriefsPerDay = 8
	}
	return &Service{Pool: pool, Q: dbgen.New(pool), Log: log, Vault: vault, Weather: w, AI: ai, Limits: l, HA: &haClient{}, Now: time.Now, discovers: map[string][]time.Time{}}
}

// Guide is one source-backed seasonal fact about a plant.
type Guide struct {
	ID, PlantID, Text, Publisher, URL string
	Months                            []int
}

type Problem struct {
	Code, Field, Message string
	Revision             *int
}

func (p *Problem) Error() string { return p.Message }
func invalid(field, msg string) error {
	return &Problem{Code: "VALIDATION", Field: field, Message: msg}
}
func missing(msg string) error { return &Problem{Code: "NOT_FOUND", Message: msg} }
func changed(rev int32) error {
	n := int(rev)
	return &Problem{Code: "CONFLICT", Message: "This changed somewhere else. Reload before saving.", Revision: &n}
}

// ---- settings ----

type Settings struct {
	PhotoChecks, DailyBrief *bool // nil follows the automatic rule
	PhotoOn, BriefOn        bool  // what will actually happen
	Alerts, Metric          bool
	Limits                  Thresholds
	Revision                int
	Vision, Text            insights.ChatStatus
}

func (s *Service) Settings(ctx context.Context, ws pgtype.UUID) (Settings, error) {
	out := Settings{Alerts: true, Limits: usual}
	row, err := s.Q.WatchSettings(ctx, ws)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if err != nil { // never chosen: follow where the garden is
		ws, err := s.Q.GetWorkspaceByID(ctx, ws)
		if err != nil {
			return out, err
		}
		out.Metric = !fahrenheit(ws.Timezone)
	} else {
		out.Alerts, out.Metric, out.Revision = row.Alerts, row.Units == "METRIC", int(row.Revision)
		for _, v := range []struct {
			from pgtype.Numeric
			to   *float64
		}{{row.FrostC, &out.Limits.Frost}, {row.HeatC, &out.Limits.Heat}, {row.WindKmh, &out.Limits.Wind}} {
			if n := number(&v.from); n != nil {
				*v.to = *n
			}
		}
		if row.PhotoChecks.Valid {
			out.PhotoChecks = &row.PhotoChecks.Bool
		}
		if row.DailyBrief.Valid {
			out.DailyBrief = &row.DailyBrief.Bool
		}
	}
	if s.AI != nil {
		out.Vision = s.AI.ChatStatus(ctx, ws, aiconnection.Vision)
		out.Text = s.AI.ChatStatus(ctx, ws, aiconnection.Garden)
	} else {
		out.Vision.Reason, out.Text.Reason = "Connect a model in Settings to turn this on.", "Connect a model in Settings to turn this on."
	}
	decide := func(choice *bool, st insights.ChatStatus) bool {
		if !st.Available {
			return false
		}
		if choice != nil {
			return *choice
		}
		return st.Local // hosted models wait for an explicit yes
	}
	out.PhotoOn, out.BriefOn = decide(out.PhotoChecks, out.Vision), decide(out.DailyBrief, out.Text)
	return out, nil
}

func (s *Service) SaveSettings(ctx context.Context, ws pgtype.UUID, in Settings) (Settings, error) {
	cur, err := s.Settings(ctx, ws)
	if err != nil {
		return cur, err
	}
	if cur.Revision != in.Revision {
		return cur, changed(int32(cur.Revision))
	}
	l := in.Limits
	switch {
	case !(l.Frost >= -15 && l.Frost <= 12):
		return cur, invalid("frostC", "Choose a frost line between -15 and 12°C (5 and 54°F).")
	case !(l.Heat >= 20 && l.Heat <= 50):
		return cur, invalid("heatC", "Choose a heat line between 20 and 50°C (68 and 122°F).")
	case !(l.Wind >= 20 && l.Wind <= 150):
		return cur, invalid("windKmh", "Choose a wind line between 20 and 150 km/h (12 and 93 mph).")
	}
	p := dbgen.SaveWatchSettingsParams{WorkspaceID: ws, Alerts: in.Alerts, Units: "IMPERIAL", FrostC: *numeric(&l.Frost, 1), HeatC: *numeric(&l.Heat, 1), WindKmh: *numeric(&l.Wind, 1)}
	if in.Metric {
		p.Units = "METRIC"
	}
	if in.PhotoChecks != nil {
		p.PhotoChecks = pgtype.Bool{Bool: *in.PhotoChecks, Valid: true}
	}
	if in.DailyBrief != nil {
		p.DailyBrief = pgtype.Bool{Bool: *in.DailyBrief, Valid: true}
	}
	if _, err = s.Q.SaveWatchSettings(ctx, p); err != nil {
		return cur, err
	}
	return s.Settings(ctx, ws)
}

// ---- the whole picture ----

type View struct {
	Report
	Settings  Settings
	Days      []Day
	FetchedAt *time.Time
	Area      string
	Sensors   []dbgen.SoilSensorsRow
	Brief     *Brief
	BriefBusy bool
	BriefFail string
	// Watered lists plants whose watering was recorded after the brief.
	Watered []string
	Checks  []PhotoCheck
}

func (s *Service) zone(ws dbgen.Workspace) *time.Location {
	if z, err := time.LoadLocation(ws.Timezone); err == nil {
		return z
	}
	return time.UTC
}

func (s *Service) input(ctx context.Context, ws dbgen.Workspace, st Settings, sensors []dbgen.SoilSensorsRow, checks []PhotoCheck) (Input, error) {
	now := s.Now()
	in := Input{Now: now, Zone: s.zone(ws), Metric: st.Metric, Limits: &st.Limits}
	if ws.Latitude != nil && ws.Longitude != nil {
		in.Latitude = number(ws.Latitude)
	}
	today := now.In(in.Zone)
	rows, err := s.Q.GardenWeatherDays(ctx, dbgen.GardenWeatherDaysParams{WorkspaceID: ws.ID, FromDay: date(today.AddDate(0, 0, -7)), ToDay: date(today.AddDate(0, 0, 6))})
	if err != nil {
		return in, err
	}
	for _, r := range rows {
		d := dayOf(r)
		in.Days = append(in.Days, d)
		if in.Fetched == nil || r.FetchedAt.Time.After(*in.Fetched) {
			t := r.FetchedAt.Time
			in.Fetched = &t
		}
	}
	readings, err := s.Q.SoilReadingsSince(ctx, dbgen.SoilReadingsSinceParams{WorkspaceID: ws.ID, Bucket: stamp(now.AddDate(0, 0, -7))})
	if err != nil {
		return in, err
	}
	series := map[pgtype.UUID][]Reading{}
	for _, r := range readings {
		if v := number(&r.MoisturePct); v != nil {
			series[r.SensorID] = append(series[r.SensorID], Reading{At: r.ObservedAt.Time, Pct: *v})
		}
	}
	for _, r := range sensors {
		sensor := Sensor{ID: id(r.ID), Name: r.Name, PlantID: id(r.PlantID), LocationID: id(r.LocationID), DryBelow: int(r.DryBelow), WetAbove: int(r.WetAbove), Readings: series[r.ID], BatteryVolts: number(r.BatteryVolts), BatteryLow: r.BatteryLow.Bool}
		if r.BatteryPct.Valid {
			v := int(r.BatteryPct.Int16)
			sensor.BatteryPct = &v
		}
		// A probe silent for over a week still deserves an offline notice.
		if len(sensor.Readings) == 0 && r.LastAt.Valid {
			if v := number(&r.LastPct); v != nil {
				sensor.Readings = []Reading{{At: r.LastAt.Time, Pct: *v}}
			}
		}
		in.Sensors = append(in.Sensors, sensor)
	}
	plants, err := s.Q.WatchPlants(ctx, ws.ID)
	if err != nil {
		return in, err
	}
	for _, r := range plants {
		p := Plant{ID: id(r.ID), Name: r.Name, Placement: r.Placement, LocationID: id(r.LocationID), LocationName: r.LocationName.String, Situation: r.Situation, Cultivar: r.Cultivar.String, ScientificName: r.ScientificName.String, Category: string(r.Category), Waterings30d: int(r.Waterings30d), PotLiters: number(r.PotVolumeLiters), NeedSet: r.WaterNeed.String, Revision: int(r.WatchRevision)}
		if r.Tender.Valid {
			v := r.Tender.Bool
			p.TenderSet = &v
		}
		if r.LastWater.Valid {
			t := r.LastWater.Time
			p.LastWater = &t
		}
		in.Plants = append(in.Plants, p)
	}
	if in.History, err = s.history(ctx, ws, in); err != nil {
		return in, err
	}
	in.Photos = speaking(checks, now)
	return in, nil
}

// skyOf names the day by what a gardener would remember of it. The provider's
// code is the worst hour, so it only decides storms and snow.
func skyOf(rain *float64, cloud, code pgtype.Int2) string {
	c := code.Int16
	switch {
	case code.Valid && c >= 95:
		return "STORM"
	case code.Valid && (c >= 71 && c <= 77 || c == 85 || c == 86):
		return "SNOW"
	case rain != nil && *rain >= 0.5: // a trace is not a rainy day
		return "RAIN"
	case !cloud.Valid:
		return ""
	case cloud.Int16 < 30:
		return "CLEAR"
	case cloud.Int16 <= 70:
		return "PARTLY_CLOUDY"
	}
	return "CLOUDY"
}

func dayOf(r dbgen.GardenWeatherDay) Day {
	d := Day{Date: r.Day.Time.Format(time.DateOnly), High: number(r.HighC), Low: number(r.LowC), Rain: number(r.RainMm), ET0: number(r.Et0Mm), Wind: number(r.WindKmh)}
	if r.RainChance.Valid {
		c := int(r.RainChance.Int16)
		d.RainChance = &c
	}
	d.Sky = skyOf(d.Rain, r.CloudPct, r.WmoCode)
	if len(r.HourlyC) > 0 {
		_ = json.Unmarshal(r.HourlyC, &d.Hourly) // absent hours fall back to the daily low
	}
	return d
}

// history condenses the past months for the long-term trends.
func (s *Service) history(ctx context.Context, ws dbgen.Workspace, in Input) (History, error) {
	h := History{Soil: map[string][]SoilWeek{}, Watered: map[string][]string{}}
	weeks, err := s.Q.SoilWeeks(ctx, dbgen.SoilWeeksParams{WorkspaceID: ws.ID, Now: stamp(in.Now)})
	if err != nil {
		return h, err
	}
	for _, w := range weeks {
		h.Soil[id(w.SensorID)] = append(h.Soil[id(w.SensorID)], SoilWeek{Ago: int(w.WeeksAgo), Days: int(w.Days), Mean: w.Mean, Low: w.Low, High: w.High})
	}
	water, err := s.Q.WateringDays(ctx, dbgen.WateringDaysParams{WorkspaceID: ws.ID, Zone: in.Zone.String(), Now: stamp(in.Now)})
	if err != nil {
		return h, err
	}
	for _, w := range water {
		h.Watered[id(w.PlantID)] = append(h.Watered[id(w.PlantID)], w.Day.Time.Format(time.DateOnly))
	}
	today := in.Now.In(in.Zone)
	days, err := s.Q.GardenWeatherDays(ctx, dbgen.GardenWeatherDaysParams{WorkspaceID: ws.ID, FromDay: date(today.AddDate(0, 0, -60)), ToDay: date(today.AddDate(0, 0, -1))})
	for _, d := range days {
		h.Days = append(h.Days, dayOf(d))
	}
	return h, err
}

type PlantInput struct {
	PlantID, WaterNeed string // an empty need is automatic
	Tender             *bool
	Revision           int
}

// SavePlant records what the gardener knows about one plant's needs.
func (s *Service) SavePlant(ctx context.Context, ws pgtype.UUID, in PlantInput) error {
	pid, err := parse(in.PlantID)
	if err != nil {
		return missing("Plant not found.")
	}
	if _, err = s.Q.GetPlant(ctx, dbgen.GetPlantParams{ID: pid, WorkspaceID: ws}); errors.Is(err, pgx.ErrNoRows) {
		return missing("Plant not found.")
	} else if err != nil {
		return err
	}
	p := dbgen.SavePlantWatchSettingsParams{WorkspaceID: ws, PlantID: pid, WaterNeed: text(in.WaterNeed), Revision: int32(in.Revision)}
	if in.Tender != nil {
		p.Tender = pgtype.Bool{Bool: *in.Tender, Valid: true}
	}
	n, err := s.Q.SavePlantWatchSettings(ctx, p)
	if err == nil && n == 0 {
		cur, e := s.Q.PlantWatchSettings(ctx, dbgen.PlantWatchSettingsParams{WorkspaceID: ws, PlantID: pid})
		if e != nil {
			return e
		}
		return changed(cur.Revision)
	}
	return err
}

func (s *Service) View(ctx context.Context, wsID pgtype.UUID) (View, error) {
	var out View
	ws, err := s.Q.GetWorkspaceByID(ctx, wsID)
	if err != nil {
		return out, err
	}
	if out.Settings, err = s.Settings(ctx, wsID); err != nil {
		return out, err
	}
	if out.Sensors, err = s.Q.SoilSensors(ctx, wsID); err != nil {
		return out, err
	}
	if out.Checks, err = s.PhotoChecks(ctx, wsID, "", 60); err != nil {
		return out, err
	}
	in, err := s.input(ctx, ws, out.Settings, out.Sensors, out.Checks)
	if err != nil {
		return out, err
	}
	out.Report, out.Days, out.FetchedAt = Analyze(in), in.Days, in.Fetched
	out.Area = "Your garden"
	if ws.LocationLabel.String != "" {
		out.Area = ws.LocationLabel.String
	}
	if row, err := s.Q.LatestReadyBrief(ctx, wsID); err == nil {
		b := Brief{ID: id(row.ID), Day: row.LocalDay.Time.Format(time.DateOnly), CreatedAt: row.FinishedAt.Time, Model: row.Model.String}
		if json.Unmarshal(row.Result, &b.BriefResult) == nil {
			out.Brief = &b
			fresh, err := s.Q.WateredSince(ctx, dbgen.WateredSinceParams{WorkspaceID: wsID, CreatedAt: row.CreatedAt})
			if err != nil {
				return out, err
			}
			for _, p := range fresh {
				out.Watered = append(out.Watered, id(p))
			}
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if row, err := s.Q.LatestBrief(ctx, wsID); err == nil {
		out.BriefBusy = row.State == "PENDING" || row.State == "RUNNING"
		if row.State == "FAILED" {
			out.BriefFail = row.Error.String
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	return out, nil
}

type Point struct {
	At  time.Time
	Pct float64
}

func (s *Service) Series(ctx context.Context, ws pgtype.UUID, sensorID string, days int) ([]Point, error) {
	sid, err := parse(sensorID)
	if err != nil || days < 1 || days > 90 {
		return nil, invalid("days", "Choose a sensor and between 1 and 90 days.")
	}
	rows, err := s.Q.SoilReadingSeries(ctx, dbgen.SoilReadingSeriesParams{WorkspaceID: ws, ID: sid, Bucket: stamp(s.Now().AddDate(0, 0, -days))})
	if err != nil {
		return nil, err
	}
	out := []Point{}
	for _, r := range rows {
		if v := number(&r.Pct); v != nil {
			out = append(out, Point{At: r.At.Time, Pct: *v})
		}
	}
	return out, nil
}

// ---- sources and sensors ----

type HAInput struct {
	BaseURL  string
	Token    *string // nil keeps the saved token
	Pin      string
	Enabled  bool
	Revision int
}

func (s *Service) haPurpose(ws pgtype.UUID) string { return "home-assistant|" + id(ws) }

func (s *Service) source(ctx context.Context, ws pgtype.UUID, kind string) (dbgen.SensorSource, bool, error) {
	row, err := s.Q.SensorSource(ctx, dbgen.SensorSourceParams{WorkspaceID: ws, Kind: kind})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	return row, err == nil, err
}

// SaveHomeAssistant proves the address and token work before storing them, so
// a saved connection is a working one.
func (s *Service) SaveHomeAssistant(ctx context.Context, ws pgtype.UUID, in HAInput) ([]Entity, error) {
	base, err := normalizeHA(in.BaseURL)
	if err != nil {
		return nil, err
	}
	fingerprint, err := normalizeFingerprint(in.Pin)
	if err != nil {
		return nil, err
	}
	if fingerprint != "" && !strings.HasPrefix(base, "https://") {
		return nil, invalid("certificateFingerprint", "A certificate fingerprint only applies to an https:// address.")
	}
	old, exists, err := s.source(ctx, ws, HomeAssistant)
	if err != nil {
		return nil, err
	}
	if exists && int(old.Revision) != in.Revision || !exists && in.Revision != 0 {
		return nil, changed(old.Revision)
	}
	token := ""
	switch {
	case in.Token != nil && strings.TrimSpace(*in.Token) != "":
		token = strings.TrimSpace(*in.Token)
		if len(token) > 4096 || strings.ContainsAny(token, "\r\n\t ") {
			return nil, invalid("token", "Paste the whole long-lived access token, without spaces.")
		}
	case exists && old.BaseUrl == base:
		if token, err = s.Vault.Open(old.CredentialCiphertext, s.haPurpose(ws)); err != nil {
			return nil, invalid("token", "The saved token cannot be opened. Paste it again.")
		}
	default:
		// Never forward a saved token to a different address.
		return nil, invalid("token", "Paste a long-lived access token for this address.")
	}
	if token == "" {
		return nil, invalid("token", "Paste a long-lived access token from your Home Assistant profile.")
	}
	entities := []Entity{}
	if in.Enabled {
		if err = s.reserveDiscover(ws); err != nil {
			return nil, err
		}
		if entities, err = s.HA.moisture(ctx, haHome{base, token, fingerprint}); err != nil {
			return nil, err
		}
	}
	sealed, err := s.Vault.Seal(token, s.haPurpose(ws))
	if err != nil {
		return nil, err
	}
	row, err := s.Q.SaveSensorSource(ctx, dbgen.SaveSensorSourceParams{ID: s.ids.New(), WorkspaceID: ws, Kind: HomeAssistant, BaseUrl: base, CredentialCiphertext: sealed, Enabled: in.Enabled, TlsFingerprint: text(fingerprint)})
	if err != nil {
		return nil, err
	}
	return s.markAdded(ctx, row.ID, entities)
}

func (s *Service) markAdded(ctx context.Context, source pgtype.UUID, entities []Entity) ([]Entity, error) {
	have, err := s.Q.SourceSensors(ctx, source)
	if err != nil {
		return nil, err
	}
	added := map[string]bool{}
	for _, h := range have {
		added[h.ExternalID] = true
	}
	for i := range entities {
		entities[i].Added = added[entities[i].ID]
	}
	return entities, nil
}

func (s *Service) reserveDiscover(ws pgtype.UUID) error {
	s.discoverMu.Lock()
	defer s.discoverMu.Unlock()
	keep := []time.Time{}
	for _, t := range s.discovers[id(ws)] {
		if time.Since(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	if len(keep) >= 40 {
		return invalid("input", "Too many connection attempts this hour. Try again later.")
	}
	s.discovers[id(ws)] = append(keep, time.Now())
	return nil
}

func (s *Service) openHA(ctx context.Context, ws pgtype.UUID) (dbgen.SensorSource, string, error) {
	row, ok, err := s.source(ctx, ws, HomeAssistant)
	if err != nil {
		return row, "", err
	}
	if !ok || row.BaseUrl == "" {
		return row, "", missing("Connect Home Assistant first.")
	}
	token, err := s.Vault.Open(row.CredentialCiphertext, s.haPurpose(ws))
	if err != nil || token == "" {
		return row, "", invalid("token", "The saved token cannot be opened. Paste it again.")
	}
	return row, token, nil
}

func (s *Service) Discover(ctx context.Context, ws pgtype.UUID) ([]Entity, error) {
	row, token, err := s.openHA(ctx, ws)
	if err != nil {
		return nil, err
	}
	if err = s.reserveDiscover(ws); err != nil {
		return nil, err
	}
	entities, err := s.HA.moisture(ctx, haHome{row.BaseUrl, token, row.TlsFingerprint.String})
	if err != nil {
		return nil, err
	}
	return s.markAdded(ctx, row.ID, entities)
}

// AddEntities starts watching the chosen probes and backfills recent history,
// so trends are useful immediately instead of next week.
func (s *Service) AddEntities(ctx context.Context, ws pgtype.UUID, picked []string) error {
	if len(picked) == 0 || len(picked) > 50 {
		return invalid("entityIds", "Choose between 1 and 50 sensors.")
	}
	all, err := s.Discover(ctx, ws)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, e := range all {
		names[e.ID] = e.Name
	}
	row, _, err := s.openHA(ctx, ws)
	if err != nil {
		return err
	}
	for _, e := range picked {
		if names[e] == "" {
			return invalid("entityIds", "One of those sensors is no longer in Home Assistant. Search again.")
		}
	}
	for _, e := range picked {
		if _, err = s.Q.AddSoilSensor(ctx, dbgen.AddSoilSensorParams{ID: s.ids.New(), WorkspaceID: ws, SourceID: row.ID, ExternalID: e, Name: clip(names[e], 160)}); err != nil {
			return err
		}
	}
	return s.SyncHomeAssistant(ctx, row)
}

type SensorInput struct {
	ID, Name, PlantID, LocationID string
	DryBelow, WetAbove, Revision  int
}

func (s *Service) SaveSensor(ctx context.Context, ws pgtype.UUID, in SensorInput) error {
	sid, err := parse(in.ID)
	if err != nil {
		return missing("Sensor not found.")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 160 {
		return invalid("name", "Give the sensor a name of up to 160 characters.")
	}
	if in.DryBelow < 0 || in.WetAbove > 100 || in.DryBelow >= in.WetAbove {
		return invalid("dryBelow", "The dry line must be below the wet line, both between 0 and 100.")
	}
	if in.PlantID != "" && in.LocationID != "" {
		return invalid("plantId", "Place a sensor with one plant or one location, not both.")
	}
	p := dbgen.UpdateSoilSensorParams{WorkspaceID: ws, ID: sid, Name: in.Name, DryBelow: int16(in.DryBelow), WetAbove: int16(in.WetAbove), Revision: int32(in.Revision)}
	if in.PlantID != "" {
		if p.PlantID, err = parse(in.PlantID); err == nil {
			_, err = s.Q.GetPlant(ctx, dbgen.GetPlantParams{ID: p.PlantID, WorkspaceID: ws})
		}
		if err != nil {
			return invalid("plantId", "That plant was not found.")
		}
	}
	if in.LocationID != "" {
		if p.LocationID, err = parse(in.LocationID); err == nil {
			_, err = s.Q.GetLocation(ctx, dbgen.GetLocationParams{ID: p.LocationID, WorkspaceID: ws})
		}
		if err != nil {
			return invalid("locationId", "That location was not found.")
		}
	}
	_, err = s.Q.UpdateSoilSensor(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		cur, e := s.Q.SoilSensor(ctx, dbgen.SoilSensorParams{WorkspaceID: ws, ID: sid})
		if e != nil {
			return missing("Sensor not found.")
		}
		return changed(cur.Revision)
	}
	return err
}

func (s *Service) RemoveSensor(ctx context.Context, ws pgtype.UUID, sensorID string) error {
	sid, err := parse(sensorID)
	if err != nil {
		return missing("Sensor not found.")
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		if err := q.IgnoreGatewayChannel(ctx, dbgen.IgnoreGatewayChannelParams{WorkspaceID: ws, ID: sid}); err != nil {
			return err
		}
		n, err := q.DeleteSoilSensor(ctx, dbgen.DeleteSoilSensorParams{WorkspaceID: ws, ID: sid})
		if err == nil && n == 0 {
			return missing("Sensor not found.")
		}
		return err
	})
}

// RestoreChannel lets a removed gateway channel return with its next upload.
func (s *Service) RestoreChannel(ctx context.Context, ws pgtype.UUID, channel string) error {
	n, err := s.Q.RestoreGatewayChannel(ctx, dbgen.RestoreGatewayChannelParams{WorkspaceID: ws, Channel: channel})
	if err == nil && n == 0 {
		return missing("That channel is not on the removed list.")
	}
	return err
}

func (s *Service) RemoveSource(ctx context.Context, ws pgtype.UUID, kind string) error {
	n, err := s.Q.DeleteSensorSource(ctx, dbgen.DeleteSensorSourceParams{WorkspaceID: ws, Kind: kind})
	if err == nil && n == 0 {
		return missing("That connection was already removed.")
	}
	return err
}

// NewToken returns a bearer token once; only its hash is stored.
func (s *Service) NewToken(ctx context.Context, ws pgtype.UUID, kind string) (string, error) {
	if kind == HomeAssistant {
		if _, ok, err := s.source(ctx, ws, kind); err != nil {
			return "", err
		} else if !ok {
			return "", missing("Connect Home Assistant first.")
		}
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	_, err := s.Q.SetSensorToken(ctx, dbgen.SetSensorTokenParams{ID: s.ids.New(), WorkspaceID: ws, Kind: kind, IngestTokenHash: text(tokenHash(token))})
	return token, err
}
func tokenHash(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

func (s *Service) byToken(ctx context.Context, token, kind string) (dbgen.SensorSource, bool) {
	if len(token) != 32 {
		return dbgen.SensorSource{}, false
	}
	row, err := s.Q.SensorSourceByToken(ctx, text(tokenHash(token)))
	return row, err == nil && row.Kind == kind
}

// ---- small conversions ----

func id(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	v, _ := u.Value()
	out, _ := v.(string)
	return out
}
func parse(v string) (pgtype.UUID, error) {
	var u pgtype.UUID
	err := u.Scan(v)
	return u, err
}
func number(n *pgtype.Numeric) *float64 {
	if n == nil || !n.Valid {
		return nil
	}
	v, err := n.Float64Value()
	if err != nil || !v.Valid {
		return nil
	}
	return &v.Float64
}
func numeric(v *float64, places int) *pgtype.Numeric {
	if v == nil {
		return nil
	}
	var n pgtype.Numeric
	if n.Scan(strconv.FormatFloat(*v, 'f', places, 64)) != nil {
		return nil
	}
	return &n
}
func date(t time.Time) pgtype.Date {
	d, _ := time.Parse(time.DateOnly, t.Format(time.DateOnly))
	return pgtype.Date{Time: d, Valid: true}
}
func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
func text(v string) pgtype.Text            { return pgtype.Text{String: v, Valid: v != ""} }
func clip(v string, n int) string {
	r := []rune(strings.TrimSpace(v))
	if len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return string(r)
}
