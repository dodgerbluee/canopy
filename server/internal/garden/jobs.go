package garden

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/platform"
)

const (
	weatherEvery = 3 * time.Hour
	briefHour    = 6 // local morning, after the overnight forecast update
	perTick      = 4 // photo checks per tick, so one busy day never starves the brief
)

// SenseArgs collects evidence; ThinkArgs spends model time on it. They are
// separate so a slow model can never delay a soil reading.
type SenseArgs struct{}

func (SenseArgs) Kind() string { return "garden.sense" }

type ThinkArgs struct{}

func (ThinkArgs) Kind() string { return "garden.think" }

type SenseWorker struct {
	river.WorkerDefaults[SenseArgs]
	Svc *Service
}

func (w *SenseWorker) Timeout(*river.Job[SenseArgs]) time.Duration { return 4 * time.Minute }
func (w *SenseWorker) Work(ctx context.Context, _ *river.Job[SenseArgs]) error {
	return w.Svc.Sense(ctx)
}

type ThinkWorker struct {
	river.WorkerDefaults[ThinkArgs]
	Svc *Service
}

// Every call of a tick, each with its one repair, fits inside the job.
func (w *ThinkWorker) Timeout(*river.Job[ThinkArgs]) time.Duration {
	return (perTick+1)*2*w.Svc.Limits.CallTimeout + time.Minute
}
func (w *ThinkWorker) Work(ctx context.Context, _ *river.Job[ThinkArgs]) error {
	return w.Svc.Think(ctx)
}

// ForecastArgs fetches one garden's outlook as soon as its place is known.
// The place is part of the identity, so a second move is not a duplicate.
type ForecastArgs struct {
	WorkspaceID string `json:"workspaceId"`
	Place       string `json:"place"`
}

func (ForecastArgs) Kind() string { return "garden.forecast" }
func (ForecastArgs) InsertOpts() river.InsertOpts {
	// Finished jobs do not count: moving back to an earlier place fetches again.
	return river.InsertOpts{MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

type ForecastWorker struct {
	river.WorkerDefaults[ForecastArgs]
	Svc *Service
}

func (w *ForecastWorker) Timeout(*river.Job[ForecastArgs]) time.Duration { return time.Minute }
func (w *ForecastWorker) Work(ctx context.Context, job *river.Job[ForecastArgs]) error {
	wsID, err := parse(job.Args.WorkspaceID)
	if err != nil {
		return river.JobCancel(err)
	}
	ws, err := w.Svc.Q.GetWorkspaceByID(ctx, wsID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return w.Svc.refreshWeather(ctx, ws, w.Svc.Now())
}

// ForecastSoon asks the worker for the outlook at the garden's saved place.
// refreshWeather skips a place whose forecast is still fresh.
func (s *Service) ForecastSoon(ctx context.Context, queue *platform.RiverClient, wsID pgtype.UUID) error {
	if queue == nil {
		return nil
	}
	ws, err := s.Q.GetWorkspaceByID(ctx, wsID)
	if err != nil {
		return err
	}
	lat, lon := number(ws.Latitude), number(ws.Longitude)
	if lat == nil || lon == nil {
		return nil
	}
	_, err = queue.Insert(ctx, ForecastArgs{WorkspaceID: id(ws.ID), Place: fmt.Sprintf("%.4f,%.4f", *lat, *lon)}, nil)
	return err
}

func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(5*time.Minute), func() (river.JobArgs, *river.InsertOpts) {
			return SenseArgs{}, &river.InsertOpts{MaxAttempts: 1, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: 4 * time.Minute}}
		}, &river.PeriodicJobOpts{ID: "garden.sense", RunOnStart: true}),
		river.NewPeriodicJob(river.PeriodicInterval(20*time.Second), func() (river.JobArgs, *river.InsertOpts) {
			return ThinkArgs{}, &river.InsertOpts{MaxAttempts: 1, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: 15 * time.Second}}
		}, &river.PeriodicJobOpts{ID: "garden.think", RunOnStart: true}),
	}
}

// Sense refreshes soil and weather, then raises alerts. One garden's or one
// provider's failure never stops the others.
func (s *Service) Sense(ctx context.Context) error {
	now := s.Now()
	var failed error
	sources, err := s.Q.EnabledHomeAssistantSources(ctx)
	if err != nil {
		return err
	}
	for _, src := range sources {
		if err := s.SyncHomeAssistant(ctx, src); err != nil {
			s.Log.Warn("home assistant sync failed", "workspace", id(src.WorkspaceID), "err", err)
		}
	}
	workspaces, err := s.Q.WatchWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, ws := range workspaces {
		if err := s.refreshWeather(ctx, ws, now); err != nil {
			s.Log.Warn("garden outlook unavailable", "workspace", id(ws.ID), "err", err)
		}
		if err := s.alert(ctx, ws); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	if err := s.Q.PruneSoilReadings(ctx, stamp(now.AddDate(-1, -1, 0))); err != nil {
		return err
	}
	if err := s.Q.PruneWeatherDays(ctx, date(now.AddDate(-2, 0, 0))); err != nil {
		return err
	}
	if err := s.Q.PruneGardenAICalls(ctx, stamp(now.AddDate(0, -3, 0))); err != nil {
		return err
	}
	return errors.Join(failed, s.Q.PruneBriefs(ctx, stamp(now.AddDate(0, -6, 0))))
}

func (s *Service) refreshWeather(ctx context.Context, ws dbgen.Workspace, now time.Time) error {
	if s.Weather == nil || ws.Latitude == nil || ws.Longitude == nil {
		return nil
	}
	lat, lon := number(ws.Latitude), number(ws.Longitude)
	if lat == nil || lon == nil {
		return nil
	}
	last, err := s.Q.LastWeatherFetch(ctx, ws.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil && last.Valid && now.Sub(last.Time) < weatherEvery && last.Time.In(s.zone(ws)).Format(time.DateOnly) == now.In(s.zone(ws)).Format(time.DateOnly) {
		return nil
	}
	days, err := s.Weather.FetchOutlook(ctx, *lat, *lon, ws.Timezone)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		for _, d := range days {
			t, err := time.Parse(time.DateOnly, d.Day)
			if err != nil {
				return err
			}
			p := dbgen.SaveWeatherDayParams{WorkspaceID: ws.ID, Day: date(t), Latitude: *ws.Latitude, Longitude: *ws.Longitude, HighC: numeric(d.HighC, 2), LowC: numeric(d.LowC, 2), HourlyC: hours(d.HourlyC), RainMm: numeric(d.RainMm, 2), Et0Mm: numeric(d.Et0Mm, 2), WindKmh: numeric(d.WindKmh, 2), FetchedAt: stamp(now)}
			p.RainChance, p.CloudPct, p.WmoCode = small(d.RainChance), small(d.CloudPct), small(d.Code)
			if err := q.SaveWeatherDay(ctx, p); err != nil {
				return err
			}
		}
		return nil
	})
}

func small(v *int) pgtype.Int2 {
	if v == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: int16(*v), Valid: true}
}

func hours(v []*float64) []byte {
	if len(v) == 0 {
		return nil
	}
	raw, _ := json.Marshal(v)
	return raw
}

// alert sends each urgent condition to the inbox once. A dry probe can speak
// again only on a later day, so a slow afternoon is not a stream of notices.
func (s *Service) alert(ctx context.Context, ws dbgen.Workspace) error {
	st, err := s.Settings(ctx, ws.ID)
	if err != nil || !st.Alerts {
		return err
	}
	sensors, err := s.Q.SoilSensors(ctx, ws.ID)
	if err != nil {
		return err
	}
	in, err := s.input(ctx, ws, st, sensors, nil)
	if err != nil {
		return err
	}
	for _, g := range Analyze(in).Signals {
		key, ref := "", ws.ID
		if g.Repeat {
			// Still cold. Said already, unless nobody was told: alerts were off,
			// or the garden's place was set in the middle of the cold spell.
			if g.Kind != "FROST" {
				continue
			}
			told, err := s.Q.FrostAlertSince(ctx, dbgen.FrostAlertSinceParams{WorkspaceID: ws.ID, CreatedAt: stamp(in.Now.AddDate(0, 0, -3))})
			if err != nil {
				return err
			}
			if told {
				continue
			}
		}
		switch {
		case g.Kind == "FROST" && g.Severity == Act, g.Kind == "HEAT" && g.Severity == Act:
			key = g.Kind + "|" + g.Day
		case g.Kind == "SENSOR_BATTERY":
			// Once a month until the cell is changed.
			key = g.Key + "|" + in.Now.In(in.Zone).Format("2006-01")
		case g.Kind == "SOIL_DRY" && g.Severity == Act:
			// Quiet overnight: nobody waters at 3 AM.
			if h := in.Now.In(in.Zone).Hour(); h < 7 || h >= 21 {
				continue
			}
			key = g.Key + "|" + in.Now.In(in.Zone).Format(time.DateOnly)
		case g.Kind == "SENSOR_OFFLINE":
			for _, r := range sensors {
				if id(r.ID) == g.SensorID && r.LastAt.Valid {
					key = g.Key + "|" + r.LastAt.Time.UTC().Format(time.RFC3339)
				}
			}
		}
		if key == "" {
			continue
		}
		if g.SensorID != "" {
			if v, err := parse(g.SensorID); err == nil {
				ref = v
			}
		}
		if err := s.notify(ctx, ws, key, ref, g.Title, g.Detail); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) notify(ctx context.Context, ws dbgen.Workspace, key string, ref pgtype.UUID, title, body string) error {
	return s.Q.InsertNotification(ctx, dbgen.InsertNotificationParams{ID: s.ids.New(), WorkspaceID: ws.ID, OwnerID: ws.OwnerID, Channel: dbgen.NotificationChannelINAPP,
		DedupKey: "garden|" + key, RefKind: "GARDEN_WATCH", RefID: ref, Title: clip(title, 280), Body: clip(body, 4000)})
}

// Think works through new photos first, then the day's brief, so the brief
// can use what the photos showed.
func (s *Service) Think(ctx context.Context) error {
	// A slow model outlasts the tick that started it. One thinker at a time
	// keeps a home machine from being asked for everything at once.
	if s.AI == nil || !s.thinking.TryLock() {
		return nil
	}
	defer s.thinking.Unlock()
	stale := s.stale()
	if err := s.Q.FailExhaustedPhotoChecks(ctx, stale); err != nil {
		return err
	}
	if err := s.Q.FailExhaustedBriefs(ctx, stale); err != nil {
		return err
	}
	workspaces, err := s.Q.WatchWorkspaces(ctx)
	if err != nil {
		return err
	}
	for _, ws := range workspaces {
		if err := s.think(ctx, ws); err != nil {
			return err
		}
	}
	return nil
}

// stale is when a claim counts as abandoned: later than any live call could be.
func (s *Service) stale() pgtype.Timestamptz {
	return stamp(time.Now().Add(-max(10*time.Minute, 2*s.Limits.CallTimeout+2*time.Minute)))
}

func (s *Service) think(ctx context.Context, ws dbgen.Workspace) error {
	st, err := s.Settings(ctx, ws.ID)
	if err != nil {
		return err
	}
	if st.PhotoOn {
		if _, err = s.Q.EnqueuePhotoChecks(ctx, ws.ID); err != nil {
			return err
		}
	}
	if st.Vision.Available {
		for i := 0; i < perTick; i++ {
			if s.allow(ctx, ws.ID, "photo", st.Vision.Local) != nil {
				break // the queue simply waits for tomorrow
			}
			more, err := s.runPhotoCheck(ctx, ws, st)
			if err != nil {
				return err
			}
			if !more {
				break
			}
		}
	}
	if !st.Text.Available || s.allow(ctx, ws.ID, "brief", st.Text.Local) != nil {
		return nil
	}
	if local := s.Now().In(s.zone(ws)); st.BriefOn && local.Hour() >= briefHour {
		if _, err := s.Q.CreateBrief(ctx, dbgen.CreateBriefParams{ID: s.ids.New(), WorkspaceID: ws.ID, LocalDay: date(local)}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	_, err = s.runBrief(ctx, ws, st)
	return err
}
