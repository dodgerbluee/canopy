package graphql

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"canopy/server/internal/garden"
	"canopy/server/internal/transport/graphql/gql"
	"canopy/server/internal/transport/graphql/scalars"
)

func optional(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
func optionalDate(v string) *scalars.Date {
	if _, err := time.Parse(time.DateOnly, v); err != nil {
		return nil
	}
	d := scalars.Date(v)
	return &d
}
func optionalTime(t *time.Time) *scalars.DateTime {
	if t == nil {
		return nil
	}
	v := scalars.DateTime(*t)
	return &v
}
func pgTime(t pgtype.Timestamptz) *scalars.DateTime {
	if !t.Valid {
		return nil
	}
	return optionalTime(&t.Time)
}
func orEmpty(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (r *Resolver) garden(ctx context.Context) (pgtype.UUID, *garden.Service, error) {
	p, err := principal(ctx)
	if err != nil {
		return pgtype.UUID{}, nil, err
	}
	if r.Garden == nil {
		return p.WorkspaceID, nil, capabilityUnavailable("garden watch")
	}
	return p.WorkspaceID, r.Garden, nil
}

// forecastSoon follows a saved location. The place is already stored and the
// worker looks again every few minutes, so a queue fault only costs time.
func (r *Resolver) forecastSoon(ctx context.Context, ws pgtype.UUID) {
	if r.Garden == nil || r.Coll == nil {
		return
	}
	if err := r.Garden.ForecastSoon(ctx, r.Coll.Queue, ws); err != nil {
		r.Garden.Log.Warn("first forecast not queued", "err", err)
	}
}

func gardenProblems(ctx context.Context, err error) ([]*gql.MutationProblem, error) {
	if err == nil {
		return []*gql.MutationProblem{}, nil
	}
	var p *garden.Problem
	if errors.As(err, &p) {
		return []*gql.MutationProblem{{Code: gql.ProblemCode(p.Code), Field: optional(p.Field), Message: p.Message, CurrentRevision: p.Revision}}, nil
	}
	return nil, internalError(ctx, err)
}
func watchPayload(ctx context.Context, err error) (*gql.WatchPayload, error) {
	problems, fatal := gardenProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	return &gql.WatchPayload{Ok: err == nil, Problems: problems}, nil
}

func needChoice(v string) *gql.WaterNeed {
	if v == "" {
		return nil
	}
	n := gql.WaterNeed(v)
	return &n
}

func watchSettingsOut(s garden.Settings) *gql.WatchSettings {
	units := gql.MeasurementUnitsImperial
	if s.Metric {
		units = gql.MeasurementUnitsMetric
	}
	return &gql.WatchSettings{PhotoChecks: s.PhotoChecks, DailyBrief: s.DailyBrief, PhotoChecksActive: s.PhotoOn, DailyBriefActive: s.BriefOn,
		PhotoUnavailableReason: optional(s.Vision.Reason), BriefUnavailableReason: optional(s.Text.Reason), PhotoModelLocal: s.Vision.Local, BriefModelLocal: s.Text.Local,
		PhotoModel: optional(s.Vision.Model), BriefModel: optional(s.Text.Model), Alerts: s.Alerts, Units: units, FrostC: s.Limits.Frost, HeatC: s.Limits.Heat, WindKmh: s.Limits.Wind, Revision: s.Revision}
}
func photoCheckOut(c garden.PhotoCheck) *gql.PhotoCheck {
	out := &gql.PhotoCheck{ID: c.ID, PlantID: c.PlantID, PlantName: c.PlantName, PhotoID: c.PhotoID, AssetID: c.AssetID, State: gql.PhotoCheckState(c.State), Headline: optional(c.Result.Headline),
		Observations: orEmpty(c.Result.Observations), Changes: orEmpty(c.Result.Changes), Lookouts: []*gql.PhotoLookout{}, NextStep: optional(c.Result.NextStep), Compared: c.Compared, Dismissed: c.Dismissed,
		Model: optional(c.Model), Error: optional(c.Error), CreatedAt: scalars.DateTime(c.CreatedAt)}
	if c.Verdict != "" {
		v := gql.PhotoVerdict(c.Verdict)
		out.Verdict = &v
	}
	for _, l := range c.Result.Lookouts {
		out.Lookouts = append(out.Lookouts, &gql.PhotoLookout{Text: l.Text, Confidence: gql.LookoutConfidence(l.Confidence)})
	}
	return out
}
func photoChecksOut(in []garden.PhotoCheck) []*gql.PhotoCheck {
	out := []*gql.PhotoCheck{}
	for _, c := range in {
		out = append(out, photoCheckOut(c))
	}
	return out
}

func gardenWatchOut(v garden.View) *gql.GardenWatch {
	out := &gql.GardenWatch{Area: v.Area, SeasonNote: optional(v.SeasonNote), WeatherState: gql.WatchWeatherState(v.WeatherState), WeatherFetchedAt: optionalTime(v.FetchedAt), WaterBalanceMm: v.BalanceMM,
		Days: []*gql.WatchDay{}, Signals: []*gql.WatchSignal{}, Watering: []*gql.WateringOutlook{}, Sensors: []*gql.SoilSensor{}, BriefPending: v.BriefBusy, BriefError: optional(v.BriefFail),
		PhotoChecks: photoChecksOut(v.Checks), Settings: watchSettingsOut(v.Settings)}
	if d := optionalDate(v.Today); d != nil {
		out.Today = *d
	}
	if v.Season != "" {
		s := gql.GardenSeason(v.Season)
		out.Season = &s
	}
	for _, d := range v.Days {
		if day := optionalDate(d.Date); day != nil {
			var sky *gql.WatchSky
			if d.Sky != "" {
				v := gql.WatchSky(d.Sky)
				sky = &v
			}
			out.Days = append(out.Days, &gql.WatchDay{Day: *day, Sky: sky, Forecast: d.Date >= v.Today, HighC: d.High, LowC: d.Low, RainMm: d.Rain, RainChance: d.RainChance, Et0Mm: d.ET0, WindKmh: d.Wind})
		}
	}
	for _, s := range v.Signals {
		out.Signals = append(out.Signals, &gql.WatchSignal{Key: s.Key, Kind: s.Kind, Severity: gql.WatchSeverity(s.Severity), Title: s.Title, Detail: s.Detail, Day: optionalDate(s.Day), PlantIds: orEmpty(s.PlantIDs), SensorID: optional(s.SensorID)})
	}
	for _, o := range v.Outlooks {
		out.Watering = append(out.Watering, &gql.WateringOutlook{PlantID: o.PlantID, PlantName: o.PlantName, State: gql.WaterState(o.State), Reason: o.Reason, SensorID: optional(o.SensorID), NextCheck: optionalDate(o.NextCheck),
			WaterNeed: gql.WaterNeed(o.Need), WaterNeedChoice: needChoice(o.NeedSet), FrostTender: o.Tender, FrostTenderChoice: o.TenderSet, SettingsRevision: o.Revision})
	}
	soil := map[string]garden.Soil{}
	for _, s := range v.Soil {
		soil[s.SensorID] = s
	}
	for _, r := range v.Sensors {
		id, _ := r.ID.Value()
		s := soil[id.(string)]
		item := &gql.SoilSensor{ID: s.SensorID, Name: r.Name, Source: gql.SensorSourceKind(r.SourceKind), DryBelow: int(r.DryBelow), WetAbove: int(r.WetAbove), DryLine: s.DryLine, WetLine: s.WetLine, State: gql.SoilState(s.State),
			MoisturePct: s.Pct, ObservedAt: optionalTime(s.At), ChangePerDay: s.PerDay, DaysToDry: s.DaysToDry, LastWettedAt: optionalTime(s.LastWetting), LowBattery: s.LowBattery, Revision: int(r.Revision)}
		if r.PlantID.Valid {
			p, _ := r.PlantID.Value()
			item.PlantID, item.PlantName = optional(p.(string)), optional(r.PlantName.String)
		}
		if r.LocationID.Valid {
			l, _ := r.LocationID.Value()
			item.LocationID, item.LocationName = optional(l.(string)), optional(r.LocationName.String)
		}
		out.Sensors = append(out.Sensors, item)
	}
	if b := v.Brief; b != nil {
		g := &gql.GardenBrief{ID: b.ID, Headline: b.Headline, Summary: b.Summary, Lookouts: []*gql.BriefLookout{}, Trends: []*gql.BriefTrend{}, Model: optional(b.Model), CreatedAt: scalars.DateTime(b.CreatedAt), WateredSince: orEmpty(v.Watered)}
		if d := optionalDate(b.Day); d != nil {
			g.Day = *d
		}
		for _, l := range b.Lookouts {
			g.Lookouts = append(g.Lookouts, &gql.BriefLookout{Title: l.Title, Why: l.Why, Action: l.Action, Severity: gql.WatchSeverity(l.Severity), SignalKeys: orEmpty(l.Signals), PlantIds: orEmpty(l.PlantIDs)})
		}
		for _, t := range b.Trends {
			g.Trends = append(g.Trends, &gql.BriefTrend{Text: t.Text, SignalKeys: orEmpty(t.Signals)})
		}
		out.Brief = g
	}
	return out
}

func (q queryResolver) GardenWatch(ctx context.Context) (*gql.GardenWatch, error) {
	ws, g, err := q.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	v, err := g.View(ctx, ws)
	if err != nil {
		return nil, internalError(ctx, err)
	}
	row, err := g.Q.GetWorkspaceByID(ctx, ws)
	if err != nil {
		return nil, internalError(ctx, err)
	}
	out := gardenWatchOut(v)
	out.Timezone = row.Timezone
	return out, nil
}
func (q queryResolver) SoilSeries(ctx context.Context, sensorID string, days int) ([]*gql.SoilPoint, error) {
	ws, g, err := q.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	points, err := g.Series(ctx, ws, sensorID, days)
	if err != nil {
		return nil, readProblem(ctx, err)
	}
	out := []*gql.SoilPoint{}
	for _, p := range points {
		out = append(out, &gql.SoilPoint{At: scalars.DateTime(p.At), Pct: p.Pct})
	}
	return out, nil
}
func (q queryResolver) PhotoChecks(ctx context.Context, plantID string) ([]*gql.PhotoCheck, error) {
	ws, g, err := q.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	checks, err := g.PhotoChecks(ctx, ws, plantID, 20)
	if err != nil {
		return nil, readProblem(ctx, err)
	}
	return photoChecksOut(checks), nil
}
func (q queryResolver) SensorSources(ctx context.Context) ([]*gql.SensorSource, error) {
	ws, g, err := q.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := g.Q.SensorSources(ctx, ws)
	if err != nil {
		return nil, internalError(ctx, err)
	}
	out := []*gql.SensorSource{}
	for _, r := range rows {
		out = append(out, &gql.SensorSource{Kind: gql.SensorSourceKind(r.Kind), BaseURL: optional(r.BaseUrl), HasCredential: len(r.CredentialCiphertext) > 0, HasToken: r.IngestTokenHash.Valid, CertificateFingerprint: optional(r.TlsFingerprint.String), Enabled: r.Enabled,
			LastAttemptAt: pgTime(r.LastAttemptAt), LastSuccessAt: pgTime(r.LastSuccessAt), LastError: optional(r.LastError.String), RemovedChannels: orEmpty(r.IgnoredChannels), Revision: int(r.Revision)})
	}
	return out, nil
}

func discoveryOut(ctx context.Context, found []garden.Entity, err error) (*gql.SoilDiscoveryPayload, error) {
	problems, fatal := gardenProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	out := &gql.SoilDiscoveryPayload{Sensors: []*gql.SoilSensorCandidate{}, Problems: problems}
	for _, e := range found {
		out.Sensors = append(out.Sensors, &gql.SoilSensorCandidate{EntityID: e.ID, Name: e.Name, MoisturePct: e.Pct, Added: e.Added, LikelySoil: e.Likely})
	}
	return out, nil
}

func (m mutationResolver) SaveWatchSettings(ctx context.Context, in gql.SaveWatchSettingsInput) (*gql.WatchSettingsPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	current, err := g.Settings(ctx, ws)
	if err != nil {
		return nil, internalError(ctx, err)
	}
	limits := current.Limits
	for _, v := range []struct{ from, to *float64 }{{in.FrostC, &limits.Frost}, {in.HeatC, &limits.Heat}, {in.WindKmh, &limits.Wind}} {
		if v.from != nil {
			*v.to = *v.from
		}
	}
	s, err := g.SaveSettings(ctx, ws, garden.Settings{PhotoChecks: in.PhotoChecks, DailyBrief: in.DailyBrief, Alerts: in.Alerts, Metric: in.Units == gql.MeasurementUnitsMetric, Limits: limits, Revision: in.ExpectedRevision})
	problems, fatal := gardenProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	return &gql.WatchSettingsPayload{Settings: watchSettingsOut(s), Problems: problems}, nil
}
func (m mutationResolver) SavePlantWatch(ctx context.Context, in gql.SavePlantWatchInput) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	v := garden.PlantInput{PlantID: in.PlantID, Tender: in.FrostTender, Revision: in.ExpectedRevision}
	if in.WaterNeed != nil {
		v.WaterNeed = string(*in.WaterNeed)
	}
	return watchPayload(ctx, g.SavePlant(ctx, ws, v))
}
func (m mutationResolver) SaveHomeAssistant(ctx context.Context, in gql.SaveHomeAssistantInput) (*gql.SoilDiscoveryPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	v := garden.HAInput{BaseURL: in.BaseURL, Token: in.Token, Enabled: in.Enabled, Revision: in.ExpectedRevision}
	if in.CertificateFingerprint != nil {
		v.Pin = *in.CertificateFingerprint
	}
	found, err := g.SaveHomeAssistant(ctx, ws, v)
	return discoveryOut(ctx, found, err)
}
func (m mutationResolver) DiscoverSoilSensors(ctx context.Context) (*gql.SoilDiscoveryPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	found, err := g.Discover(ctx, ws)
	return discoveryOut(ctx, found, err)
}
func (m mutationResolver) AddSoilSensors(ctx context.Context, ids []string) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.AddEntities(ctx, ws, ids))
}
func (m mutationResolver) SaveSoilSensor(ctx context.Context, in gql.SaveSoilSensorInput) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	v := garden.SensorInput{ID: in.ID, Name: in.Name, DryBelow: in.DryBelow, WetAbove: in.WetAbove, Revision: in.ExpectedRevision}
	if in.PlantID != nil {
		v.PlantID = *in.PlantID
	}
	if in.LocationID != nil {
		v.LocationID = *in.LocationID
	}
	return watchPayload(ctx, g.SaveSensor(ctx, ws, v))
}
func (m mutationResolver) RemoveSoilSensor(ctx context.Context, id string) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.RemoveSensor(ctx, ws, id))
}
func (m mutationResolver) RestoreSoilChannel(ctx context.Context, channel string) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.RestoreChannel(ctx, ws, channel))
}
func (m mutationResolver) RemoveSensorSource(ctx context.Context, kind gql.SensorSourceKind) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.RemoveSource(ctx, ws, string(kind)))
}
func (m mutationResolver) RotateSensorToken(ctx context.Context, kind gql.SensorSourceKind) (*gql.SensorTokenPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	token, err := g.NewToken(ctx, ws, string(kind))
	problems, fatal := gardenProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	return &gql.SensorTokenPayload{Token: optional(token), Problems: problems}, nil
}
func (m mutationResolver) RequestPhotoCheck(ctx context.Context, photoID string) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.RequestPhotoCheck(ctx, ws, photoID))
}
func (m mutationResolver) DismissPhotoCheck(ctx context.Context, id string) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.DismissPhotoCheck(ctx, ws, id))
}
func (m mutationResolver) RequestGardenBrief(ctx context.Context) (*gql.WatchPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	return watchPayload(ctx, g.RequestBrief(ctx, ws))
}
func (m mutationResolver) ChatGarden(ctx context.Context, question string, history []*gql.ChatTurnInput, photoID *string) (*gql.GardenChatPayload, error) {
	ws, g, err := m.r.garden(ctx)
	if err != nil {
		return nil, err
	}
	turns := []garden.Turn{}
	for _, t := range history {
		turns = append(turns, garden.Turn{Mine: t.Mine, Text: t.Text})
	}
	photo := ""
	if photoID != nil {
		photo = *photoID
	}
	a, err := g.Ask(ctx, ws, question, turns, photo)
	problems, fatal := gardenProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	out := &gql.GardenChatPayload{Answer: optional(a.Text), Sources: []*gql.ChatSource{}, PlantIds: orEmpty(a.PlantIDs), Problems: problems}
	for _, s := range a.Sources {
		out.Sources = append(out.Sources, &gql.ChatSource{Key: s.Key, Text: s.Text, URL: optional(s.URL)})
	}
	return out, nil
}
func (m mutationResolver) DiscoverAIModels(ctx context.Context, in gql.SaveAIConnectionInput) (*gql.AIModelsPayload, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if m.r.AIConnections == nil {
		return nil, capabilityUnavailable("AI connection settings")
	}
	models, err := m.r.AIConnections.Models(ctx, p.WorkspaceID, aiInput(in))
	problems, fatal := aiProblems(ctx, err)
	if fatal != nil {
		return nil, fatal
	}
	return &gql.AIModelsPayload{Models: orEmpty(models), Problems: problems}, nil
}

func readProblem(ctx context.Context, err error) error {
	var p *garden.Problem
	if errors.As(err, &p) {
		e := gqlerror.Errorf("%s", p.Message)
		setCode(e, p.Code)
		return e
	}
	return internalError(ctx, err)
}
