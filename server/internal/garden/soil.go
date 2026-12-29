package garden

import "math"

// Frozen soil holds its water as ice, which a capacitance probe cannot see:
// it reads dry however wet the bed was. Freezing builds with degrees below
// zero and eases twice as fast above it, as thawing from the surface does.
const (
	frozenGround = 8.0 // degree-days, about the first hard week
	frozenPot    = 3.0 // containers have no ground heat
)

func meanTemp(d Day) *float64 {
	if d.High == nil || d.Low == nil {
		return nil
	}
	v := (*d.High + *d.Low) / 2
	return &v
}

func frozen(in Input, past, ahead []Day, pot bool) bool {
	days := past
	if h := in.History.Days; len(past) > 0 && len(h) > len(past) {
		days = h[max(0, len(h)-21):]
	}
	if len(ahead) > 0 {
		days = append(append([]Day{}, days...), ahead[0])
	}
	index := 0.0
	for _, d := range days {
		m := meanTemp(d)
		if m == nil {
			continue
		}
		if *m <= 0 {
			index -= *m
		} else {
			index = math.Max(0, index-2**m)
		}
	}
	if pot {
		return index >= frozenPot
	}
	return index >= frozenGround
}

// frozenProbe says whether a dry reading is ice rather than drought. Plants
// at the probe decide; an empty bed is judged as open ground.
func frozenProbe(in Input, v Soil, outlooks []Outlook, past, ahead []Day) bool {
	if v.State != "DRY" {
		return false
	}
	seen := false
	for _, o := range outlooks {
		for _, id := range o.considered {
			if id == v.SensorID {
				if !o.frozen {
					return false
				}
				seen = true
			}
		}
	}
	return seen || frozen(in, past, ahead, false)
}

// probes picks the reading that speaks for a plant. Its own probes beat those
// of its bed, a working probe beats a silent one, and where several work the
// driest decides, because that is where roots suffer first. A second probe is
// returned only when one side is dry and the other very wet.
func probes(p Plant, all []Sensor, soil map[string]Soil, o *Outlook) (*Sensor, *Sensor) {
	own, bed := []*Sensor{}, []*Sensor{}
	for i := range all {
		s := &all[i]
		if p.ID != "" && s.PlantID == p.ID {
			own = append(own, s)
		} else if s.PlantID == "" && s.LocationID != "" && s.LocationID == p.LocationID {
			bed = append(bed, s)
		}
	}
	works := func(s *Sensor) bool { v := soil[s.ID]; return v.Pct != nil && v.State != "OFFLINE" }
	var silent *Sensor
	for _, group := range [][]*Sensor{own, bed} {
		var driest, wettest *Sensor
		over := func(s *Sensor) float64 { return *soil[s.ID].Pct - float64(s.DryBelow) }
		for _, s := range group {
			if !works(s) {
				if silent == nil {
					silent = s
				}
				continue
			}
			o.considered = append(o.considered, s.ID)
			if driest == nil || over(s) < over(driest) {
				driest = s
			}
			if wettest == nil || over(s) > over(wettest) {
				wettest = s
			}
		}
		if driest == nil {
			continue
		}
		dry, wet := soil[driest.ID].State == "DRY", soil[wettest.ID].State == "WET"
		if dry && wet {
			return driest, wettest
		}
		if wet {
			return wettest, nil
		}
		return driest, nil
	}
	return silent, nil
}
