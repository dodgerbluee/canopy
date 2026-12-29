package garden

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	dbgen "canopy/server/db/generated"
)

var soilField = regexp.MustCompile(`^soilmoisture([1-9]|1[0-6])$`)

// EcowittHandler accepts a gateway's "Customized" upload in Ecowitt protocol.
// It works without Home Assistant. New channels appear as unplaced sensors.
// The gateway's PASSKEY and every other field are ignored and never logged.
func (s *Service) EcowittHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		src, ok := s.byToken(r.Context(), r.PathValue("token"), Ecowitt)
		if !ok {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		now := s.Now()
		for key, values := range r.PostForm {
			m := soilField.FindStringSubmatch(key)
			if m == nil || len(values) != 1 {
				continue
			}
			v := percent(values[0])
			if v == nil {
				continue
			}
			sensor, err := s.Q.AddGatewaySensor(r.Context(), dbgen.AddGatewaySensorParams{ID: s.ids.New(), SourceID: src.ID, ExternalID: key, Name: "Soil sensor " + m[1]})
			if errors.Is(err, pgx.ErrNoRows) { // removed by the owner
				continue
			}
			if err == nil {
				// Server time: gateways without internet drift badly.
				err = s.Q.AddSoilReading(r.Context(), dbgen.AddSoilReadingParams{SensorID: sensor.ID, ObservedAt: stamp(now), MoisturePct: *numeric(v, 2)})
			}
			if volts := percent(r.PostForm.Get("soilbatt" + m[1])); err == nil && volts != nil {
				err = s.Q.SetSensorBattery(r.Context(), dbgen.SetSensorBatteryParams{ID: sensor.ID, BatteryVolts: numeric(volts, 2)})
			}
			if err != nil {
				s.Log.Error("ecowitt reading not stored", "err", err)
				http.Error(w, "not stored", http.StatusInternalServerError)
				return
			}
		}
		if err := s.Q.MarkSensorSource(r.Context(), dbgen.MarkSensorSourceParams{ID: src.ID, At: stamp(now)}); err != nil {
			s.Log.Warn("ecowitt status not saved", "err", err)
		}
		_, _ = w.Write([]byte("OK"))
	}
}

// SummaryHandler gives Home Assistant a small read-only status it can turn
// into sensors and automations.
func (s *Service) SummaryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		src, ok := s.byToken(r.Context(), token, HomeAssistant)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		v, err := s.View(r.Context(), src.WorkspaceID)
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		water, check, urgent := []string{}, []string{}, 0
		for _, o := range v.Outlooks {
			switch o.State {
			case WaterNow:
				water = append(water, o.PlantName)
			case CheckSoil:
				check = append(check, o.PlantName)
			}
		}
		top := quiet(v.Report)
		attention := 0
		for _, sig := range v.Signals { // most severe first
			if sig.Severity == Info { // trends and calm facts ask for nothing
				continue
			}
			if attention++; attention == 1 {
				top = sig.Title
			}
			if sig.Severity == Act {
				urgent++
			}
		}
		out := map[string]any{"attention": attention, "urgent": urgent, "top": clip(top, 250), "water_count": len(water), "water": water, "check_count": len(check), "check": check, "season": v.Season}
		if v.Brief != nil {
			out["brief"] = clip(v.Brief.Headline, 250)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(out)
	}
}

// quiet is the headline when nothing needs attention. It never calls a garden
// quiet that nothing is watching.
func quiet(r Report) string {
	for _, p := range r.Soil {
		if p.Pct != nil && p.State != "OFFLINE" {
			return "All quiet"
		}
	}
	switch r.WeatherState {
	case "READY":
		return "All quiet"
	case "WAITING":
		return "Waiting for the first forecast"
	case "STALE":
		return "The forecast is out of date"
	}
	return "Nothing checked yet: set the garden location or connect soil sensors"
}
