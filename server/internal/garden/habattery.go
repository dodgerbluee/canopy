package garden

import (
	"math"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	dbgen "canopy/server/db/generated"
)

// battery is what Home Assistant knows about a probe's cell. Integrations
// disagree on the form: volts, percent, or only a low-battery flag.
type battery struct {
	volts, pct *float64
	low        *bool
}

var kindWords = map[string]bool{"moisture": true, "humidity": true, "battery": true, "batt": true, "voltage": true, "volts": true, "level": true, "percent": true, "percentage": true, "low": true, "wh51": true}

// stem is an entity id without the words that say what it measures, so a
// probe and its battery share one. "soil" stays: on an Ecowitt gateway
// channel 1 of the soil probes and of the thermometers are different devices.
func stem(entity string) string {
	_, name, _ := strings.Cut(entity, ".")
	keep := []string{}
	for _, w := range strings.Split(name, "_") {
		if !kindWords[w] {
			keep = append(keep, w)
		}
	}
	return strings.Join(keep, "_")
}

func batteries(states []haState) map[string]battery {
	out := map[string]battery{}
	for _, s := range states {
		domain, name, _ := strings.Cut(s.EntityID, ".")
		class := s.Attributes.DeviceClass
		if class != "battery" && !(strings.Contains(name, "batt") && (class == "voltage" || class == "")) {
			continue
		}
		key := stem(s.EntityID)
		if key == "" {
			continue
		}
		b := out[key]
		v, err := strconv.ParseFloat(strings.TrimSpace(s.State), 64)
		number := err == nil && !math.IsNaN(v) && v >= 0
		switch {
		case domain == "binary_sensor" && (s.State == "on" || s.State == "off"):
			low := s.State == "on"
			b.low = &low
		case domain == "sensor" && number && s.Attributes.Unit == "V" && v <= 100:
			b.volts = &v
		case domain == "sensor" && number && s.Attributes.Unit == "%" && v <= 100:
			b.pct = &v
		default:
			continue
		}
		out[key] = b
	}
	return out
}

func (b battery) params(sensor pgtype.UUID) dbgen.SetSensorBatteryParams {
	p := dbgen.SetSensorBatteryParams{ID: sensor, BatteryVolts: numeric(b.volts, 2)}
	if b.pct != nil {
		p.BatteryPct = pgtype.Int2{Int16: int16(math.Round(*b.pct)), Valid: true}
	}
	if b.low != nil {
		p.BatteryLow = pgtype.Bool{Bool: *b.low, Valid: true}
	}
	return p
}
