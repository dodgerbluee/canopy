// Package garden watches the garden: soil probes, a rolling weather series and
// new photos become explained lookouts and watering outlooks.
//
// The engine in this file is pure and deterministic, so every recommendation
// works with AI switched off and can be tested exactly. The AI brief is only
// allowed to talk about signals produced here. Nothing in this package records
// care: it advises, the gardener decides.
package garden

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Severity orders what deserves attention first.
const (
	Act   = "ACT"
	Watch = "WATCH"
	Info  = "INFO"
)

// Watering outlook states.
const (
	WaterNow    = "WATER"         // a fresh probe reads below its dry line
	CheckSoil   = "CHECK"         // the water balance says it is probably dry
	Watered     = "WATERED"       // watered moments ago; the probe has yet to follow
	WaterSoon   = "SOON"          // expected to dry out within two days
	HoldRain    = "HOLD_FOR_RAIN" // dry, but useful rain is on the way
	TooWet      = "TOO_WET"
	WaterOK     = "OK"
	WaterNoIdea = "UNKNOWN"
)

const (
	soilFresh     = 3 * time.Hour // probes report every minute or so; a gap this long is a fault
	hardFrostC    = -2.0
	heavyRainMM   = 25.0
	rainEfficient = 0.8  // share of rain that reaches the root zone
	usefulRainMM  = 6.0  // less than this rarely changes a watering decision
	containerMM   = 8.0  // evaporative loss a container tolerates
	groundMM      = 25.0 // about an inch, the usual in-ground weekly target
	lowBatteryV   = 1.2  // WH51 runs on one AA cell
	lowBatteryPct = 15
	soakTime      = 3 * time.Hour // water needs this long to reach a buried probe
	drainTime     = 12 * time.Hour
)

type Day struct {
	Date                       string
	High, Low, Rain, ET0, Wind *float64
	RainChance                 *int
	Sky                        string     // see skyOf; empty when unknown
	Hourly                     []*float64 // local hours 0 to 23, or empty
}
type Reading struct {
	At  time.Time
	Pct float64
}
type Sensor struct {
	ID, Name, PlantID, LocationID string
	DryBelow, WetAbove            int
	Readings                      []Reading // oldest first
	BatteryVolts                  *float64
	BatteryPct                    *int
	BatteryLow                    bool
}
type Plant struct {
	ID, Name, Placement, LocationID, LocationName, Situation string
	Cultivar, ScientificName, Category                       string
	LastWater                                                *time.Time
	Waterings30d                                             int
	PotLiters                                                *float64
	NeedSet                                                  string // LOW | MEDIUM | HIGH, or automatic when empty
	TenderSet                                                *bool
	Revision                                                 int
}

// Thresholds are the garden's own lines for weather warnings.
type Thresholds struct{ Frost, Heat, Wind float64 }

var usual = Thresholds{Frost: 2, Heat: 35, Wind: 60}

type PhotoFinding struct {
	ID, PlantID, PlantName, Verdict, Headline string
	At                                        time.Time
	NewerLooksWell                            bool
}
type Input struct {
	Now      time.Time
	Zone     *time.Location
	Latitude *float64
	Metric   bool
	Days     []Day // ascending; past, today and forecast
	Fetched  *time.Time
	Sensors  []Sensor
	Plants   []Plant
	Photos   []PhotoFinding
	Limits   *Thresholds // nil uses the usual ones
	History  History
}

// Signal is one thing worth noticing plus the evidence behind it.
type Signal struct {
	Key, Kind, Severity, Title, Detail string
	Day                                string
	PlantIDs                           []string
	SensorID                           string
	// Repeat marks a cold night that follows another: still shown, not re-alerted.
	Repeat bool
}
type Soil struct {
	SensorID, Name, State string // DRY | GOOD | WET | FROZEN | OFFLINE | WAITING
	DryLine, WetLine      int    // the lines used here, after the plant's need
	Pct                   *float64
	At                    *time.Time
	PerDay                *float64 // points per day since the last wetting
	DaysToDry             *float64
	LastWetting           *time.Time
	LowBattery            bool
}
type Outlook struct {
	PlantID, PlantName, State, Reason string
	SensorID                          string
	considered                        []string // every probe that speaks for this plant
	frozen                            bool
	NextCheck                         string
	DeficitMM                         *float64
	Need, NeedSet                     string
	Tender, TenderSet                 *bool
	Revision                          int
}
type Report struct {
	Today, Season, SeasonNote string
	WeatherState              string // READY | STALE | WAITING | NOT_CONFIGURED
	BalanceMM                 *float64
	Signals                   []Signal
	Soil                      []Soil
	Outlooks                  []Outlook
}

// Season uses the latitude's hemisphere; without one it stays unknown rather
// than assuming the northern calendar.
func Season(lat *float64, day time.Time) (string, string) {
	if lat == nil {
		return "", ""
	}
	if math.Abs(*lat) < 15 {
		return "TROPICAL", "Near the equator, rain and dry spells matter more than the calendar season."
	}
	i := (int(day.Month()) % 12) / 3
	if *lat < 0 {
		i = (i + 2) % 4
	}
	return []string{"WINTER", "SPRING", "SUMMER", "AUTUMN"}[i], []string{
		"Growth is slow and roots drink little. Overwatering is the bigger risk; check the soil before adding any.",
		"New growth raises water demand week by week. Late frosts are still possible, so keep covers handy.",
		"Peak water demand. Water early and deeply, and expect containers to need checking daily in heat.",
		"Demand falls as days shorten. Space waterings out and let growth harden off before the cold.",
	}[i]
}

func AnalyzeSoil(s Sensor, now time.Time) Soil {
	out := Soil{SensorID: s.ID, Name: s.Name, State: "WAITING", DryLine: s.DryBelow, WetLine: s.WetAbove}
	out.LowBattery = s.BatteryLow || s.BatteryVolts != nil && *s.BatteryVolts > 0 && *s.BatteryVolts < lowBatteryV || s.BatteryPct != nil && *s.BatteryPct <= lowBatteryPct
	if len(s.Readings) == 0 {
		return out
	}
	last := s.Readings[len(s.Readings)-1]
	pct, at := last.Pct, last.At
	out.Pct, out.At = &pct, &at
	switch {
	case now.Sub(at) > soilFresh:
		out.State = "OFFLINE"
		return out
	case pct < float64(s.DryBelow):
		out.State = "DRY"
	case pct > float64(s.WetAbove):
		out.State = "WET"
	default:
		out.State = "GOOD"
	}
	// Drying is measured from the last wetting: a jump of six points or more
	// within three hours. Averaging across it would hide the real rate.
	start := 0
	for i := 1; i < len(s.Readings); i++ {
		for j := i - 1; j >= 0 && s.Readings[i].At.Sub(s.Readings[j].At) <= 3*time.Hour; j-- {
			if s.Readings[i].Pct-s.Readings[j].Pct >= 6 {
				start = i
				t := s.Readings[i].At
				out.LastWetting = &t
				break
			}
		}
	}
	run := s.Readings[start:]
	if len(run) < 6 || last.At.Sub(run[0].At) < 12*time.Hour {
		return out
	}
	var sx, sy, sxx, sxy float64
	for _, r := range run {
		x := r.At.Sub(run[0].At).Hours() / 24
		sx, sy, sxx, sxy = sx+x, sy+r.Pct, sxx+x*x, sxy+x*r.Pct
	}
	n := float64(len(run))
	den := n*sxx - sx*sx
	if den <= 0 {
		return out
	}
	rate := round1((n*sxy - sx*sy) / den)
	out.PerDay = &rate
	if rate <= -0.5 && pct >= float64(s.DryBelow) {
		d := round1((pct - float64(s.DryBelow)) / -rate)
		out.DaysToDry = &d
	}
	return out
}

func Analyze(in Input) Report {
	if in.Zone == nil {
		in.Zone = time.UTC
	}
	if in.Limits == nil {
		in.Limits = &usual
	}
	local := in.Now.In(in.Zone)
	today := local.Format(time.DateOnly)
	r := Report{Today: today, Signals: []Signal{}, Soil: []Soil{}, Outlooks: []Outlook{}, WeatherState: "READY"}
	r.Season, r.SeasonNote = Season(in.Latitude, local)
	switch {
	case in.Latitude == nil:
		r.WeatherState = "NOT_CONFIGURED"
	case in.Fetched == nil || len(in.Days) == 0:
		r.WeatherState = "WAITING"
	case in.Now.Sub(*in.Fetched) > 24*time.Hour:
		r.WeatherState = "STALE"
	}
	var past, ahead []Day
	if r.WeatherState == "READY" {
		for _, d := range in.Days {
			if d.Date < today {
				past = append(past, d)
			} else {
				ahead = append(ahead, d)
			}
		}
	}
	if len(past) > 7 {
		past = past[len(past)-7:]
	}
	u := units{in.Metric}
	soil := map[string]Soil{}
	in.Sensors = append([]Sensor{}, in.Sensors...)
	for i := range in.Sensors {
		in.Sensors[i].DryBelow, in.Sensors[i].WetAbove = linesFor(in.Sensors[i], in.Plants, r.Season)
		s := in.Sensors[i]
		v := AnalyzeSoil(s, in.Now)
		soil[s.ID] = v
		r.Soil = append(r.Soil, v)
	}
	outdoor := false
	for _, p := range in.Plants {
		outdoor = outdoor || p.Situation != "INDOOR"
		o := outlook(p, in, soil, past, ahead, u)
		o.Need, o.NeedSet, o.Tender, o.TenderSet, o.Revision = waterNeed(p), p.NeedSet, tender(p), p.TenderSet, p.Revision
		r.Outlooks = append(r.Outlooks, o)
	}
	rank := map[string]int{WaterNow: 0, TooWet: 1, CheckSoil: 2, Watered: 3, HoldRain: 4, WaterSoon: 5, WaterNoIdea: 6, WaterOK: 7}
	sort.SliceStable(r.Outlooks, func(i, j int) bool { return rank[r.Outlooks[i].State] < rank[r.Outlooks[j].State] })

	if outdoor || len(in.Plants) == 0 {
		r.Signals = append(r.Signals, weatherSignals(in, past, ahead, u)...)
	}
	for i := range r.Soil {
		if frozenProbe(in, r.Soil[i], r.Outlooks, past, ahead) {
			r.Soil[i].State, r.Soil[i].PerDay, r.Soil[i].DaysToDry = "FROZEN", nil, nil
			soil[r.Soil[i].SensorID] = r.Soil[i]
		}
	}
	r.Signals = append(r.Signals, soilSignals(in, soil, r.Outlooks)...)
	r.Signals = append(r.Signals, trends(in, u)...)
	for _, p := range in.Photos {
		if p.Verdict != "WATCH" && p.Verdict != "ACT" {
			continue
		}
		if p.NewerLooksWell {
			r.Signals = append(r.Signals, Signal{Key: "photo:" + p.ID, Kind: "PHOTO", Severity: Watch, Title: p.PlantName + ": " + p.Headline, PlantIDs: []string{p.PlantID},
				Detail: "From the photo added " + p.At.In(in.Zone).Format("Jan 2") + ". A newer photo looks healthy, but it may show another part. Mark this handled once you have checked."})
			continue
		}
		r.Signals = append(r.Signals, Signal{Key: "photo:" + p.ID, Kind: "PHOTO", Severity: p.Verdict,
			Title: p.PlantName + ": " + p.Headline, Detail: "From the photo added " + p.At.In(in.Zone).Format("Jan 2") + ".", PlantIDs: []string{p.PlantID}})
	}
	if bal := balance(past); bal != nil {
		r.BalanceMM = bal
	}
	order := map[string]int{Act: 0, Watch: 1, Info: 2}
	sort.SliceStable(r.Signals, func(i, j int) bool { return order[r.Signals[i].Severity] < order[r.Signals[j].Severity] })
	return r
}

// balance is rain minus evaporative demand. Days missing either value are not
// treated as dry; fewer than four complete days is not a week.
func balance(days []Day) *float64 {
	n, sum := 0, 0.0
	for _, d := range days {
		if d.Rain != nil && d.ET0 != nil {
			sum += *d.Rain*rainEfficient - *d.ET0
			n++
		}
	}
	if n < 4 {
		return nil
	}
	v := round1(sum)
	return &v
}

func outlook(p Plant, in Input, soil map[string]Soil, past, ahead []Day, u units) Outlook {
	o := Outlook{PlantID: p.ID, PlantName: p.Name, State: WaterNoIdea}
	rainSoon, rainDay := 0.0, ""
	if p.Situation == "OUTDOOR" {
		for i, d := range ahead {
			if i > 1 {
				break
			}
			if d.Rain != nil && (d.RainChance == nil || *d.RainChance >= 60) {
				rain := *d.Rain
				if i == 0 { // part of today's rain has already fallen
					rain *= float64(24-in.Now.In(in.Zone).Hour()) / 24
				}
				rainSoon += rain
				if rainDay == "" && rain >= 1 {
					rainDay = d.Date
				}
			}
		}
	}
	icy := p.Situation != "INDOOR" && p.Situation != "" && frozen(in, past, ahead, p.Placement == "CONTAINER")
	best, other := probes(p, in.Sensors, soil, &o)
	offline := ""
	if best != nil {
		v := soil[best.ID]
		o.SensorID = best.ID
		if v.Pct != nil && v.State != "OFFLINE" {
			pct := *v.Pct
			if icy && v.State != "WET" && (v.State == "DRY" || v.DaysToDry != nil && *v.DaysToDry <= 7) {
				o.frozen = true
				o.Reason = fmt.Sprintf("After days below freezing the soil here is probably frozen, and probes read low in frozen soil (%.0f%% now). Do not water until it thaws, then check by hand.", pct)
				return o
			}
			if other != nil {
				o.State = CheckSoil
				o.Reason = fmt.Sprintf("The probes here disagree: %s reads %.0f%% and %s %.0f%%. Feel the soil by the dry one before watering.", best.Name, pct, other.Name, *soil[other.ID].Pct)
				return o
			}
			if watered(p, best, v, in, &o) {
				return o
			}
			switch {
			case v.State == "DRY" && rainSoon >= usefulRainMM && pct >= float64(best.DryBelow)-8:
				o.State, o.NextCheck = HoldRain, rainDay
				o.Reason = fmt.Sprintf("Soil is at %.0f%%, just under the %d%% dry line, and about %s of rain is likely %s.", pct, best.DryBelow, u.rain(rainSoon), dayName(rainDay, in))
			case v.State == "DRY":
				o.State = WaterNow
				o.Reason = fmt.Sprintf("Soil is at %.0f%%, below the %d%% dry line%s.", pct, best.DryBelow, lineFor(p, best.DryBelow))
			case v.State == "WET":
				o.State = TooWet
				o.Reason = fmt.Sprintf("Soil is at %.0f%%, above the %d%% wet line. Skip watering and check that it drains.", pct, best.WetAbove)
			case v.DaysToDry != nil && *v.DaysToDry <= 2:
				o.State = WaterSoon
				o.NextCheck = in.Now.In(in.Zone).Add(time.Duration(*v.DaysToDry * 24 * float64(time.Hour))).Format(time.DateOnly)
				o.Reason = fmt.Sprintf("Soil is at %.0f%% and falling %.1f points a day. It should reach the dry line %s.", pct, -*v.PerDay, dayName(o.NextCheck, in))
			default:
				o.State = WaterOK
				o.Reason = fmt.Sprintf("Soil is at %.0f%%, inside its %d–%d%% range%s.", pct, best.DryBelow, best.WetAbove, lineFor(p, best.DryBelow))
				if v.DaysToDry != nil && *v.DaysToDry < 30 {
					o.NextCheck = in.Now.In(in.Zone).Add(time.Duration(*v.DaysToDry * 24 * float64(time.Hour))).Format(time.DateOnly)
					o.Reason += fmt.Sprintf(" At this pace it reaches the dry line in about %.0f days.", *v.DaysToDry)
				}
			}
			return o
		}
		offline = "The soil sensor has no current reading. "
	}
	if p.Situation == "INDOOR" {
		o.Reason = offline + "Weather does not reach indoor plants. Feel the top of the soil, or place a soil sensor here."
		return o
	}
	if p.Situation == "" {
		o.Reason = offline + "Set where this plant lives to get a watering outlook."
		return o
	}
	if in.Latitude == nil {
		o.Reason = offline + "Set your garden's location to estimate this from local rain and evaporation, or place a soil sensor here."
		return o
	}
	if len(past) < 4 || len(ahead) == 0 {
		o.Reason = offline + "A watering outlook needs a few days of local weather."
		return o
	}
	if icy {
		o.frozen = true
		o.Reason = offline + "After days below freezing the soil here is probably frozen. Wait until it thaws, then check it."
		return o
	}
	limit, where := tolerance(p, seasonNow(in))
	covered := p.Situation == "COVERED"
	lastWater := ""
	if p.LastWater != nil {
		lastWater = p.LastWater.In(in.Zone).Format(time.DateOnly)
	}
	deficit, most := 0.0, 4*limit
	// A day missing evaporation or rain is unknown, not dry: leave it out.
	// Roots in frozen soil draw nothing.
	step := func(d Day) {
		if d.ET0 == nil || (d.Rain == nil && !covered) {
			return
		}
		rain, use := 0.0, *d.ET0*seasonalUse(in.Latitude, d.Date)
		if !covered {
			rain = *d.Rain * rainEfficient
		}
		if m := meanTemp(d); m != nil && *m <= 0 {
			use = 0
		}
		deficit = math.Min(most, math.Max(0, deficit+use-rain))
	}
	// Dryness builds from the last watering or soaking rain, however long ago
	// that was, not just over the week on screen.
	run := past
	if len(in.History.Days) > len(past) {
		run = in.History.Days
	}
	for _, d := range run {
		if d.Date == lastWater {
			deficit = 0
			continue
		}
		step(d)
	}
	today := ahead[0].Date
	if lastWater >= today && lastWater != "" {
		deficit = 0
	}
	v := round1(deficit)
	o.DeficitMM = &v
	since := fmt.Sprintf("over the last %d days", len(run))
	if lastWater >= run[0].Date {
		since = "since you last watered"
	}
	drier := u.rain(deficit)
	if deficit >= most {
		drier = "more than " + drier
	}
	switch {
	case deficit >= limit && rainSoon >= usefulRainMM && rainSoon*rainEfficient >= deficit*0.6:
		o.State, o.NextCheck = HoldRain, rainDay
		o.Reason = fmt.Sprintf("Down about %s %s, but around %s of rain is likely %s.", drier, since, u.rain(rainSoon), dayName(rainDay, in))
	case deficit >= limit:
		o.State = CheckSoil
		o.Reason = fmt.Sprintf("Estimated %s drier %s, past what %s usually tolerates. Check the soil before watering.", drier, since, where)
	default:
		o.State = WaterOK
		o.Reason = fmt.Sprintf("Estimated %s drier %s, within what %s usually tolerates.", drier, since, where)
		for i, d := range ahead {
			step(d)
			if deficit >= limit {
				o.NextCheck = d.Date
				if i <= 2 {
					o.State = WaterSoon
				}
				if i == 0 {
					o.Reason += " It gets close to that by this evening."
				} else {
					o.Reason += " Likely to need a check " + dayName(d.Date, in) + "."
				}
				break
			}
		}
	}
	o.Reason = offline + o.Reason
	return o
}

func weatherSignals(in Input, past, ahead []Day, u units) []Signal {
	out := []Signal{}
	exposed := []string{}
	pots := []string{}
	for _, p := range in.Plants {
		if p.Situation == "INDOOR" {
			continue
		}
		exposed = append(exposed, p.ID)
		if p.Placement == "CONTAINER" {
			pots = append(pots, p.ID)
		}
	}
	hour := in.Now.In(in.Zone).Hour()
	var heat, wet, wind *Day
	heatDays := 0
	for i := range ahead {
		d := &ahead[i]
		if d.High != nil && *d.High >= in.Limits.Heat && (i > 0 || hour < 19) {
			heatDays++
			if heat == nil || *d.High > *heat.High {
				heat = d
			}
		}
		if i < 4 && d.Rain != nil && *d.Rain >= heavyRainMM && (d.RainChance == nil || *d.RainChance >= 50) && (wet == nil || *d.Rain > *wet.Rain) {
			wet = d
		}
		if i < 4 && d.Wind != nil && *d.Wind >= in.Limits.Wind && (wind == nil || *d.Wind > *wind.Wind) {
			wind = d
		}
	}
	if g := frostSignal(in, past, ahead, exposed, u); g != nil {
		out = append(out, *g)
	}
	if heat != nil {
		sev := Watch
		if heatDays >= 3 || *heat.High >= in.Limits.Heat+5 {
			sev = Act
		}
		out = append(out, Signal{Key: "heat:" + heat.Date, Kind: "HEAT", Severity: sev, Title: fmt.Sprintf("Heat peaking at %s %s", u.temp(*heat.High), dayName(heat.Date, in)), Day: heat.Date, PlantIDs: pots,
			Detail: fmt.Sprintf("%s in the forecast. Water early, check containers daily, and hold off on pruning, repotting and fertilizer.", count(heatDays, "hot day"))})
	}
	if wet != nil {
		out = append(out, Signal{Key: "rain:" + wet.Date, Kind: "HEAVY_RAIN", Severity: Watch, Title: fmt.Sprintf("Heavy rain %s, about %s", dayName(wet.Date, in), u.rain(*wet.Rain)), Day: wet.Date, PlantIDs: exposed,
			Detail: "Pause watering and feeding, empty saucers, and check that containers drain. Look for leaf spots in the days after."})
	}
	if wind != nil {
		out = append(out, Signal{Key: "wind:" + wind.Date, Kind: "WIND", Severity: Watch, Title: "Strong wind " + dayName(wind.Date, in), Day: wind.Date, PlantIDs: exposed,
			Detail: fmt.Sprintf("Up to %s. Secure trellises and move top-heavy containers.", u.wind(*wind.Wind))})
	}
	week := 0.0
	known := 0
	for _, d := range past {
		if d.Rain != nil {
			week += *d.Rain
			known++
		}
	}
	next, nextKnown := 0.0, 0
	for _, d := range ahead {
		if d.Rain != nil {
			next += *d.Rain
			nextKnown++
		}
	}
	if b := balance(past); b != nil && *b <= -20 && known >= 6 && week < 3 && nextKnown >= 5 && next < 5 {
		out = append(out, Signal{Key: "dry-spell", Kind: "DRY_SPELL", Severity: Watch, Title: "A dry spell is building", PlantIDs: exposed,
			Detail: fmt.Sprintf("%s of rain in the last week and %s expected in the next, against %s of evaporation. Mulch and deep, less frequent watering help most.", u.rain(week), u.rain(next), u.rain(week*rainEfficient-*b))})
	}
	// Water demand compares like with like: mean ET0 behind and ahead.
	a, b := meanET0(past), meanET0(ahead)
	if a > 0.5 && b > 0.5 && math.Abs(b/a-1) >= 0.25 {
		s := Signal{Key: "demand", Kind: "DEMAND", Severity: Info}
		change := math.Abs(b/a-1) * 100
		if b > a {
			s.Title = fmt.Sprintf("Plants will drink about %.0f%% more this week", change)
			s.Detail = "Warmer, drier or windier days are raising evaporation. Shorten the gap between soil checks."
		} else {
			s.Title = fmt.Sprintf("Water demand is easing by about %.0f%%", change)
			s.Detail = "Cooler or damper days are ahead. Stretch out watering and let the surface dry between drinks."
		}
		s.PlantIDs = exposed
		out = append(out, s)
	}
	return out
}

func soilSignals(in Input, soil map[string]Soil, outlooks []Outlook) []Signal {
	out := []Signal{}
	names := map[string]string{}
	beds := map[string][]string{}
	for _, p := range in.Plants {
		names[p.ID] = p.Name
		if p.LocationID != "" {
			beds[p.LocationID] = append(beds[p.LocationID], p.ID)
		}
	}
	// A probe's alarm follows what its plants are told to do, so the list of
	// lookouts can never say water while the watering list says wait.
	told := map[string][]Outlook{}
	for _, o := range outlooks {
		for _, probe := range o.considered {
			told[probe] = append(told[probe], o)
		}
	}
	for _, s := range in.Sensors {
		v := soil[s.ID]
		ids := []string{}
		if s.PlantID != "" {
			ids = append(ids, s.PlantID)
		} else if s.LocationID != "" {
			ids = append(ids, beds[s.LocationID]...)
		}
		placed := s.PlantID != "" || s.LocationID != ""
		add := func(kind, sev, title, detail string) {
			out = append(out, Signal{Key: strings.ToLower(kind) + ":" + s.ID, Kind: kind, Severity: sev, Title: title, Detail: detail, PlantIDs: ids, SensorID: s.ID})
		}
		switch v.State {
		case "DRY":
			if !placed {
				break
			}
			title, sev, detail := fmt.Sprintf("%s is dry at %.0f%%", s.Name, *v.Pct), Act, fmt.Sprintf("Below its %d%% dry line. Water slowly until the reading recovers.", s.DryBelow)
			if list := told[s.ID]; len(list) > 0 && list[0].State != WaterNow { // most urgent first
				if list[0].State == Watered {
					break
				}
				sev, detail = Watch, list[0].Reason
			}
			add("SOIL_DRY", sev, title, detail)
		case "FROZEN":
			if placed {
				add("SOIL_DRY", Info, s.Name+" is probably frozen", fmt.Sprintf("It reads %.0f%%, but probes read low in frozen soil. Wait for a thaw before trusting it or watering.", *v.Pct))
			}
		case "WET":
			if list := told[s.ID]; placed && (len(list) == 0 || list[0].State == TooWet) {
				add("SOIL_WET", Watch, fmt.Sprintf("%s is very wet at %.0f%%", s.Name, *v.Pct), "Hold off watering and check drainage. Roots need air as well as water.")
			}
		case "OFFLINE":
			add("SENSOR_OFFLINE", Watch, s.Name+" stopped reporting", fmt.Sprintf("Last reading %s. Check the battery and that the probe is in range of the gateway.", v.At.In(in.Zone).Format("Jan 2, 3:04 PM")))
		}
		if v.PerDay != nil && *v.PerDay <= -8 && v.State == "GOOD" {
			add("SOIL_FAST", Watch, fmt.Sprintf("%s is drying quickly", s.Name), fmt.Sprintf("Losing %.0f points a day. Root-bound pots, heat and thin mulch are the usual reasons.", -*v.PerDay))
		}
		if v.LowBattery {
			add("SENSOR_BATTERY", Watch, s.Name+" needs a new battery soon", batteryText(s)+" Replace it before the readings stop. A WH51 takes one AA cell.")
		}
	}
	return out
}

func meanET0(days []Day) float64 {
	n, sum := 0, 0.0
	for _, d := range days {
		if d.ET0 != nil {
			sum += *d.ET0
			n++
		}
	}
	if n < 4 {
		return 0
	}
	return sum / float64(n)
}

func dayName(day string, in Input) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return "soon"
	}
	now, _ := time.Parse(time.DateOnly, in.Now.In(in.Zone).Format(time.DateOnly))
	switch d := int(t.Sub(now).Hours() / 24); {
	case d == 0:
		return "today"
	case d == 1:
		return "tomorrow"
	case d > 1 && d < 7:
		return "on " + t.Format("Monday")
	default:
		return "on " + t.Format("Jan 2")
	}
}
func count(n int, word string) string {
	if n == 1 {
		return "One " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
func round1(v float64) float64 { return math.Round(v*10) / 10 }

type units struct{ metric bool }

func (u units) temp(c float64) string {
	if u.metric {
		return fmt.Sprintf("%.0f°C", c)
	}
	return fmt.Sprintf("%.0f°F", c*9/5+32)
}
func (u units) rain(mm float64) string {
	if u.metric {
		return fmt.Sprintf("%.0f mm", mm)
	}
	return fmt.Sprintf("%.1f in", mm/25.4)
}
func (u units) wind(k float64) string {
	if u.metric {
		return fmt.Sprintf("%.0f km/h", k)
	}
	return fmt.Sprintf("%.0f mph", k*0.621371)
}
