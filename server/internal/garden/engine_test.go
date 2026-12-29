package garden

import (
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)

func f(v float64) *float64 { return &v }

// week builds seven past days, today and six ahead with constant values.
func week(rain, et0, high, low float64) []Day {
	out := []Day{}
	for i := -7; i < 7; i++ {
		out = append(out, Day{Date: noon.AddDate(0, 0, i).Format(time.DateOnly), Rain: f(rain), ET0: f(et0), High: f(high), Low: f(low)})
	}
	return out
}
func base(days []Day, plants []Plant, sensors ...Sensor) Input {
	at := noon.Add(-time.Hour)
	return Input{Now: noon, Zone: time.UTC, Latitude: f(32.8), Metric: true, Days: days, Fetched: &at, Plants: plants, Sensors: sensors}
}
func probe(from, to float64, hours int) []Reading {
	out := []Reading{}
	for i := 0; i <= hours; i++ {
		out = append(out, Reading{At: noon.Add(time.Duration(i-hours) * time.Hour), Pct: from + (to-from)*float64(i)/float64(hours)})
	}
	return out
}
func find(r Report, kind string) *Signal {
	for i := range r.Signals {
		if r.Signals[i].Kind == kind {
			return &r.Signals[i]
		}
	}
	return nil
}

func TestSeasonUsesHemisphere(t *testing.T) {
	for _, c := range []struct {
		lat   float64
		month time.Month
		want  string
	}{{33, 1, "WINTER"}, {33, 12, "WINTER"}, {33, 3, "SPRING"}, {33, 7, "SUMMER"}, {33, 11, "AUTUMN"}, {-33, 1, "SUMMER"}, {-33, 7, "WINTER"}, {-33, 10, "SPRING"}, {4, 7, "TROPICAL"}} {
		if got, _ := Season(&c.lat, time.Date(2026, c.month, 10, 0, 0, 0, 0, time.UTC)); got != c.want {
			t.Errorf("lat %v month %v = %s, want %s", c.lat, c.month, got, c.want)
		}
	}
	if got, _ := Season(nil, noon); got != "" {
		t.Fatal("season guessed without a location")
	}
}

func TestProbeDecidesBeforeWeather(t *testing.T) {
	p := []Plant{{ID: "fig", Name: "Fig", Placement: "GROUND", Situation: "OUTDOOR", LocationID: "bed"}}
	soaked := week(20, 1, 25, 15) // weather alone would say there is no need
	for _, c := range []struct {
		pct  float64
		want string
	}{{18, HoldRain}, {10, WaterNow}, {80, TooWet}, {45, WaterOK}} {
		dry := 20
		s := Sensor{ID: "s", Name: "Bed", LocationID: "bed", DryBelow: dry, WetAbove: 70, Readings: probe(c.pct, c.pct, 24)}
		if got := Analyze(base(soaked, p, s)).Outlooks[0]; got.State != c.want {
			t.Errorf("%v%% = %s (%s), want %s", c.pct, got.State, got.Reason, c.want)
		}
	}
}

func TestPlantProbeBeatsBedProbe(t *testing.T) {
	p := []Plant{{ID: "fig", Name: "Fig", Placement: "CONTAINER", Situation: "OUTDOOR", LocationID: "bed"}}
	bed := Sensor{ID: "bed", Name: "Bed", LocationID: "bed", DryBelow: 30, WetAbove: 70, Readings: probe(50, 50, 24)}
	own := Sensor{ID: "own", Name: "Pot", PlantID: "fig", DryBelow: 30, WetAbove: 70, Readings: probe(12, 12, 24)}
	if got := Analyze(base(week(0, 4, 30, 18), p, bed, own)).Outlooks[0]; got.State != WaterNow || got.SensorID != "own" {
		t.Fatalf("got %+v", got)
	}
}

func TestSoilTrendStartsAfterLastWetting(t *testing.T) {
	r := append(probe(60, 30, 48), []Reading{}...)
	for i := range r {
		r[i].At = r[i].At.Add(-49 * time.Hour)
	}
	r = append(r, probe(70, 60, 48)...) // watered, then five points a day
	v := AnalyzeSoil(Sensor{DryBelow: 30, WetAbove: 80, Readings: r}, noon)
	if v.LastWetting == nil || v.PerDay == nil || *v.PerDay != -5 || v.DaysToDry == nil || *v.DaysToDry != 6 {
		t.Fatalf("got %+v rate=%v days=%v", v, v.PerDay, v.DaysToDry)
	}
}

func TestStaleProbeIsAFaultNotAReading(t *testing.T) {
	s := Sensor{ID: "s", Name: "Pot", PlantID: "fig", DryBelow: 30, WetAbove: 70, Readings: probe(5, 5, 10)}
	in := base(week(0, 1, 25, 15), []Plant{{ID: "fig", Name: "Fig", Placement: "GROUND", Situation: "OUTDOOR"}}, s)
	in.Now = noon.Add(4 * time.Hour)
	r := Analyze(in)
	if r.Outlooks[0].State == WaterNow || find(r, "SENSOR_OFFLINE") == nil || find(r, "SOIL_DRY") != nil {
		t.Fatalf("stale reading drove advice: %+v %+v", r.Outlooks[0], r.Signals)
	}
}

func TestWaterBalanceByPlacement(t *testing.T) {
	days := week(0, 2, 28, 16) // 14 mm down over the week
	plants := []Plant{
		{ID: "pot", Name: "Pot", Placement: "CONTAINER", Situation: "OUTDOOR"},
		{ID: "bed", Name: "Bed", Placement: "GROUND", Situation: "OUTDOOR"},
		{ID: "in", Name: "Indoor", Placement: "CONTAINER", Situation: "INDOOR"},
		{ID: "none", Name: "Unplaced"},
	}
	got := map[string]string{}
	for _, o := range Analyze(base(days, plants)).Outlooks {
		got[o.PlantID] = o.State
	}
	if got["pot"] != CheckSoil || got["bed"] != WaterOK || got["in"] != WaterNoIdea || got["none"] != WaterNoIdea {
		t.Fatal(got)
	}
	// Watering this morning clears the deficit; it never asserts a wet reading.
	at := noon.Add(-3 * time.Hour)
	plants[0].LastWater = &at
	for _, o := range Analyze(base(days, plants)).Outlooks {
		if o.PlantID == "pot" && (o.State == CheckSoil || *o.DeficitMM != 0) {
			t.Fatalf("recorded watering ignored: %+v", o)
		}
	}
}

func TestRainHoldsWateringOnlyWhereItLands(t *testing.T) {
	days := week(0, 3, 28, 16)
	days[8].Rain = f(20) // tomorrow
	for situation, want := range map[string]string{"OUTDOOR": HoldRain, "COVERED": CheckSoil} {
		o := Analyze(base(days, []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: situation}})).Outlooks[0]
		if o.State != want {
			t.Errorf("%s = %s (%s)", situation, o.State, o.Reason)
		}
	}
	unlikely := 20
	days[8].RainChance = &unlikely
	if o := Analyze(base(days, []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: "OUTDOOR"}})).Outlooks[0]; o.State != CheckSoil {
		t.Errorf("held for a 20%% chance: %+v", o)
	}
}

func TestWeatherLookouts(t *testing.T) {
	p := []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: "OUTDOOR"}}
	cold := week(1, 1, 10, 6)
	cold[8].Low = f(-3)
	if s := find(Analyze(base(cold, p)), "FROST"); s == nil || s.Severity != Act || !strings.Contains(s.Title, "tomorrow") {
		t.Fatalf("frost %+v", s)
	}
	cold[8].Low, cold[12].Low = f(6), f(1)
	if s := find(Analyze(base(cold, p)), "FROST"); s == nil || s.Severity != Watch {
		t.Fatalf("distant frost %+v", s)
	}
	if s := find(Analyze(base(week(0, 6, 37, 24), p)), "HEAT"); s == nil || s.Severity != Act {
		t.Fatalf("heat %+v", s)
	}
	if find(Analyze(base(week(0, 5, 30, 18), p)), "DRY_SPELL") == nil {
		t.Fatal("dry spell missed")
	}
	if r := Analyze(base(week(3, 3, 24, 14), p)); len(r.Signals) != 0 {
		t.Fatalf("ordinary week raised %+v", r.Signals)
	}
	indoor := []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: "INDOOR"}}
	if r := Analyze(base(cold, indoor)); find(r, "FROST") != nil {
		t.Fatal("frost warned an indoor-only garden")
	}
}

func TestStaleWeatherIsNotUsed(t *testing.T) {
	in := base(week(0, 6, 40, -5), []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: "OUTDOOR"}})
	old := noon.Add(-30 * time.Hour)
	in.Fetched = &old
	r := Analyze(in)
	if r.WeatherState != "STALE" || len(r.Signals) != 0 || r.Outlooks[0].State != WaterNoIdea {
		t.Fatalf("%+v", r)
	}
}

func TestMissingWeatherIsNotDryWeather(t *testing.T) {
	days := week(0, 5, 30, 18)
	for i := range days {
		days[i].Rain = nil
	}
	r := Analyze(base(days, nil))
	if r.BalanceMM != nil || find(r, "DRY_SPELL") != nil {
		t.Fatalf("missing rain treated as zero: %+v", r)
	}
}

func TestSoonestFrostLeadsAndColdestIsNamed(t *testing.T) {
	p := []Plant{{ID: "p", Name: "Lemon", Category: "CITRUS", Placement: "CONTAINER", Situation: "OUTDOOR"}, {ID: "q", Name: "Rose", Placement: "GROUND", Situation: "OUTDOOR"}}
	days := week(1, 1, 10, 6)
	days[8].Low, days[12].Low = f(1), f(-6) // tomorrow, and a hard freeze in five days
	s := find(Analyze(base(days, p)), "FROST")
	if s == nil || s.Severity != Act || s.Day != days[8].Date || !strings.Contains(s.Title, "tomorrow") {
		t.Fatalf("the nearer frost was hidden: %+v", s)
	}
	if !strings.Contains(s.Detail, "-6°C") || !strings.Contains(s.Detail, "Most at risk: Lemon.") || !strings.Contains(s.Detail, "near 1°C") {
		t.Fatal(s.Detail)
	}
}

func TestPassedFrostStopsWarning(t *testing.T) {
	p := []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: "OUTDOOR"}}
	days := week(1, 1, 10, 6)
	days[7].Low = f(-3) // today, at dawn
	hours := make([]*float64, 24)
	for i := range hours {
		hours[i] = f(6)
	}
	hours[5] = f(-3)
	for _, hourly := range [][]*float64{hours, nil} { // with and without hourly data
		days[7].Hourly = hourly
		if s := find(Analyze(base(days, p)), "FROST"); s != nil {
			t.Fatalf("warned at noon about this morning: %+v", s)
		}
		early := base(days, p)
		early.Now = noon.Add(-9 * time.Hour) // 3 AM
		at := early.Now.Add(-time.Hour)
		early.Fetched = &at
		if s := find(Analyze(early), "FROST"); s == nil || s.Severity != Act {
			t.Fatalf("silent before dawn: %+v", s)
		}
	}
	hours[22] = f(0)
	days[7].Hourly = hours
	if s := find(Analyze(base(days, p)), "FROST"); s == nil || !strings.Contains(s.Title, "tonight") {
		t.Fatalf("tonight's frost missed: %+v", s)
	}
}

func TestColdRunIsNotANewAlertEachDay(t *testing.T) {
	p := []Plant{{ID: "p", Name: "P", Placement: "CONTAINER", Situation: "OUTDOOR"}}
	days := week(1, 1, 5, 0)
	if s := find(Analyze(base(days, p)), "FROST"); s == nil || !s.Repeat || s.Severity != Act {
		t.Fatalf("%+v", s)
	}
	days[8].Low = f(-5)
	if s := find(Analyze(base(days, p)), "FROST"); s == nil || s.Repeat {
		t.Fatalf("a sharper night is news: %+v", s)
	}
}

func TestHardyGardenIsNotRushed(t *testing.T) {
	no := false
	p := []Plant{{ID: "p", Name: "Fig", Placement: "GROUND", Situation: "OUTDOOR", TenderSet: &no}}
	days := week(1, 1, 10, 6)
	days[8].Low = f(1)
	if s := find(Analyze(base(days, p)), "FROST"); s == nil || s.Severity != Info {
		t.Fatalf("%+v", s)
	}
	warm := base(days, nil)
	warm.Limits = &Thresholds{Frost: 0, Heat: 35, Wind: 60}
	if find(Analyze(warm), "FROST") != nil {
		t.Fatal("the garden's own frost line was ignored")
	}
}

func TestDryProbeNeverContradictsTheWateringList(t *testing.T) {
	p := []Plant{{ID: "fig", Name: "Fig", Placement: "GROUND", Situation: "OUTDOOR"}}
	days := week(0, 3, 28, 16)
	days[8].Rain = f(20)
	s := Sensor{ID: "s", Name: "Bed", PlantID: "fig", DryBelow: 30, WetAbove: 70, Readings: probe(27, 27, 24)}
	r := Analyze(base(days, p, s))
	if g := find(r, "SOIL_DRY"); r.Outlooks[0].State != HoldRain || g == nil || g.Severity != Watch || !strings.Contains(g.Detail, "rain") {
		t.Fatalf("%+v %+v", r.Outlooks[0], g)
	}
	days[8].Rain = f(0)
	r = Analyze(base(days, p, s))
	if g := find(r, "SOIL_DRY"); r.Outlooks[0].State != WaterNow || g == nil || g.Severity != Act {
		t.Fatalf("%+v %+v", r.Outlooks[0], g)
	}
}

func TestWateringSettlesBeforeTheProbeDoes(t *testing.T) {
	at := func(ago time.Duration) *time.Time { v := noon.Add(-ago); return &v }
	run := func(ago time.Duration, readings []Reading) (Outlook, *Signal) {
		p := []Plant{{ID: "fig", Name: "Fig", Placement: "CONTAINER", Situation: "OUTDOOR", LastWater: at(ago)}}
		r := Analyze(base(week(0, 3, 28, 16), p, Sensor{ID: "s", Name: "Pot", PlantID: "fig", DryBelow: 30, WetAbove: 70, Readings: readings}))
		return r.Outlooks[0], find(r, "SOIL_DRY")
	}
	if o, g := run(20*time.Minute, probe(20, 20, 24)); o.State != Watered || g != nil {
		t.Fatalf("asked to water again at once: %+v %+v", o, g)
	}
	if o, g := run(6*time.Hour, probe(20, 20, 24)); o.State != CheckSoil || !strings.Contains(o.Reason, "barely moved") || g == nil || g.Severity != Watch {
		t.Fatalf("a watering that never arrived: %+v %+v", o, g)
	}
	rising := probe(15, 15, 24)
	for i := len(rising) - 5; i < len(rising); i++ {
		rising[i].Pct = 25
	}
	if o, _ := run(6*time.Hour, rising); o.State != WaterNow || !strings.Contains(o.Reason, "15% to 25%") {
		t.Fatalf("too little water: %+v", o)
	}
	if o, _ := run(3*24*time.Hour, probe(20, 20, 24)); o.State != WaterNow || strings.Contains(o.Reason, "watered at") {
		t.Fatalf("old watering still excuses: %+v", o)
	}
	soaked := probe(40, 40, 24)
	soaked[len(soaked)-1].Pct = 85
	if o, _ := run(time.Hour, soaked); o.State != WaterOK {
		t.Fatalf("fresh water called too wet: %+v", o)
	}
}

func TestPlantsAndPotsDiffer(t *testing.T) {
	small, large := 2.0, 80.0
	days := week(0, 1.3, 28, 16) // about 9 mm down over the week
	state := func(p Plant) string {
		p.ID, p.Situation = "p", "OUTDOOR"
		if p.Placement == "" {
			p.Placement = "CONTAINER"
		}
		return Analyze(base(days, []Plant{p})).Outlooks[0].State
	}
	for _, c := range []struct {
		name  string
		plant Plant
		dry   bool
	}{
		{"ordinary", Plant{Name: "Rose"}, true},
		{"by name", Plant{Name: "French lavender"}, false},
		{"by choice", Plant{Name: "Rose", NeedSet: NeedLow}, false},
		{"choice beats name", Plant{Name: "Lavender", NeedSet: NeedHigh}, true},
		{"large pot", Plant{Name: "Rose", PotLiters: &large}, false},
		{"small pot", Plant{Name: "Rose", PotLiters: &small}, true},
		{"in the ground", Plant{Name: "Rose", Placement: "GROUND"}, false},
	} {
		if got := state(c.plant); (got == CheckSoil) != c.dry {
			t.Errorf("%s = %s", c.name, got)
		}
	}
	if v := tender(Plant{Name: "Ficus carica"}); v != nil {
		t.Error("a hardy fig was guessed tender")
	}
}

func TestLongTrendsNeedBothSides(t *testing.T) {
	in := base(week(3, 3, 24, 14), []Plant{{ID: "fig", Name: "Fig", Placement: "GROUND", Situation: "OUTDOOR"}}, Sensor{ID: "s", Name: "Bed", PlantID: "fig", DryBelow: 20, WetAbove: 80, Readings: probe(40, 40, 24)})
	in.History = History{Soil: map[string][]SoilWeek{"s": {{Ago: 0, Days: 7, Mean: 40}, {Ago: 1, Days: 7, Mean: 45}}}, Watered: map[string][]string{"fig": {"2026-07-10"}}}
	if g := find(Analyze(in), "TREND"); g != nil {
		t.Fatalf("a trend from two weeks of data: %+v", g)
	}
	in.History.Soil["s"] = append(in.History.Soil["s"], SoilWeek{Ago: 3, Days: 7, Mean: 54}, SoilWeek{Ago: 4, Days: 7, Mean: 56})
	if g := find(Analyze(in), "TREND"); g == nil || g.Key != "trend:soil:s" || !strings.Contains(g.Title, "drier") {
		t.Fatalf("%+v", g)
	}
	in.History.Soil = nil
	in.History.Watered["fig"] = []string{"2026-05-20", "2026-05-30", "2026-06-10", "2026-06-18", "2026-06-22", "2026-06-27", "2026-07-02", "2026-07-08", "2026-07-13"}
	if g := find(Analyze(in), "TREND"); g == nil || !strings.Contains(g.Title, "more often") {
		t.Fatalf("%+v", g)
	}
	if v := rhythm(in.History.Watered["fig"], f(32.8)); v["SUMMER"] < 4 || v["SUMMER"] > 6 {
		t.Fatal(v)
	}
}
