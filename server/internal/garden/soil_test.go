package garden

import (
	"strings"
	"testing"
	"time"
)

// drought gives 60 observed days without rain behind the usual two weeks.
func drought(in Input, et0, high, low float64) Input {
	for i := -60; i < 0; i++ {
		in.History.Days = append(in.History.Days, Day{Date: in.Now.AddDate(0, 0, i).Format(time.DateOnly), Rain: f(0), ET0: f(et0), High: f(high), Low: f(low)})
	}
	return in
}

func TestFrozenSoilIsNotDrought(t *testing.T) {
	berry := Plant{ID: "berry", Name: "Raspberry", Placement: "GROUND", Situation: "OUTDOOR", LocationID: "bed"}
	bed := Sensor{ID: "s", Name: "Berry bed", LocationID: "bed", DryBelow: 30, WetAbove: 65, Readings: probe(9, 8, 48)}
	r := Analyze(base(week(0, 0.5, -4, -12), []Plant{berry}, bed))
	if o := r.Outlooks[0]; o.State != WaterNoIdea || !strings.Contains(o.Reason, "frozen") || !strings.Contains(o.Reason, "Do not water") {
		t.Fatalf("%+v", o)
	}
	if r.Soil[0].State != "FROZEN" {
		t.Fatalf("%+v", r.Soil[0])
	}
	if s := find(r, "SOIL_DRY"); s == nil || s.Severity != Info || strings.Contains(s.Detail, "Water slowly") {
		t.Fatalf("%+v", s)
	}
	// One cold night does not freeze the ground, and an indoor pot never does.
	if o := Analyze(base(week(0, 1, 9, -3), []Plant{berry}, bed)).Outlooks[0]; o.State != WaterNow {
		t.Fatalf("%+v", o)
	}
	berry.Situation = "INDOOR"
	if r := Analyze(base(week(0, 0.5, -4, -12), []Plant{berry}, bed)); r.Outlooks[0].State != WaterNow || r.Soil[0].State != "DRY" {
		t.Fatalf("%+v", r.Outlooks[0])
	}
	// A thaw brings the probe back.
	days := week(0, 1, -4, -12)
	for i := 3; i <= 7; i++ {
		days[i].High, days[i].Low = f(14), f(6)
	}
	berry.Situation = "OUTDOOR"
	if o := Analyze(base(days, []Plant{berry}, bed)).Outlooks[0]; o.State != WaterNow {
		t.Fatalf("%+v", o)
	}
}

func TestDrynessBuildsBeyondTheWeek(t *testing.T) {
	for _, c := range []struct {
		p         Plant
		et0       float64
		high, low float64
	}{
		{Plant{ID: "a", Name: "Apple", Placement: "GROUND", Situation: "OUTDOOR"}, 3.5, 20, 9},
		{Plant{ID: "b", Name: "Lavender", Placement: "GROUND", Situation: "OUTDOOR"}, 5.5, 30, 18},
		{Plant{ID: "c", Name: "Lemon", Placement: "CONTAINER", Situation: "COVERED"}, 1.5, 12, 4},
	} {
		r := Analyze(drought(base(week(0, c.et0, c.high, c.low), []Plant{c.p}), c.et0, c.high, c.low))
		if o := r.Outlooks[0]; o.State != CheckSoil || !strings.Contains(o.Reason, "more than") || !strings.Contains(o.Reason, "60 days") {
			t.Errorf("%s: %+v", c.p.Name, o)
		}
	}
	// A soaking rain or a watering starts the count again.
	in := drought(base(week(0, 3, 24, 12), []Plant{{ID: "a", Name: "Apple", Placement: "GROUND", Situation: "OUTDOOR"}}), 3, 24, 12)
	in.History.Days[57].Rain = f(200)
	if o := Analyze(in).Outlooks[0]; o.State == CheckSoil {
		t.Fatalf("after rain: %+v", o)
	}
	in.History.Days[57].Rain = f(0)
	when := noon.AddDate(0, 0, -20)
	in.Plants[0].LastWater = &when
	if o := Analyze(in).Outlooks[0]; o.State != CheckSoil || !strings.Contains(o.Reason, "since you last watered") {
		t.Fatalf("watered 20 days ago: %+v", o)
	}
}

func TestSeveralProbesInOneBed(t *testing.T) {
	plants := []Plant{{ID: "fig", Name: "Fig", Placement: "GROUND", Situation: "OUTDOOR", LocationID: "bed"}}
	at := func(id string, pct float64) Sensor {
		return Sensor{ID: id, Name: "Probe " + id, LocationID: "bed", DryBelow: 30, WetAbove: 65, Readings: probe(pct+2, pct, 48)}
	}
	days := week(1, 1, 25, 15)
	r := Analyze(base(days, plants, at("a", 50), at("b", 12)))
	if o := r.Outlooks[0]; o.State != WaterNow || o.SensorID != "b" {
		t.Fatalf("driest probe must decide: %+v", o)
	}
	silent := at("a", 50)
	silent.Readings = []Reading{{At: noon.Add(-30 * time.Hour), Pct: 50}}
	r = Analyze(base(days, plants, silent, at("b", 12)))
	if o := r.Outlooks[0]; o.State != WaterNow || o.SensorID != "b" {
		t.Fatalf("a silent probe must not hide a working one: %+v", o)
	}
	r = Analyze(base(days, plants, at("a", 80), at("b", 12)))
	if o := r.Outlooks[0]; o.State != CheckSoil || !strings.Contains(o.Reason, "disagree") {
		t.Fatalf("%+v", o)
	}
	for _, s := range r.Signals {
		if s.Kind == "SOIL_WET" || s.Kind == "SOIL_DRY" && s.Severity == Act {
			t.Fatalf("lookout contradicts the outlook: %+v", s)
		}
	}
	// The plant's own probe still beats the bed's.
	own := at("own", 45)
	own.PlantID, own.LocationID = "fig", ""
	if o := Analyze(base(days, plants, at("b", 12), own)).Outlooks[0]; o.State != WaterOK || o.SensorID != "own" {
		t.Fatalf("%+v", o)
	}
}

func TestNoLocationSaysSo(t *testing.T) {
	in := base(nil, []Plant{{ID: "a", Name: "Apple", Placement: "GROUND", Situation: "OUTDOOR"}})
	in.Latitude, in.Fetched = nil, nil
	if o := Analyze(in).Outlooks[0]; !strings.Contains(o.Reason, "location") {
		t.Fatalf("%+v", o)
	}
}

func TestBorrowedNamesAreNotTender(t *testing.T) {
	for name, want := range map[string]bool{"Lemon balm": false, "Lime tree (Tilia)": false, "Lemon thyme": false, "Sugar maple": false, "Desert rose": true, "Cherry tomato": true, "Meyer lemon": true, "Key lime": true, "Lime basil": true} {
		if got := tender(Plant{Name: name}); (got != nil && *got) != want {
			t.Errorf("%s tender = %v, want %v", name, got != nil, want)
		}
	}
}

func TestProbeLineFollowsThePlant(t *testing.T) {
	at := func(name string, pct float64, dry int) (Outlook, Soil) {
		in := base(week(1, 1, 25, 15), []Plant{{ID: "p", Name: name, Placement: "CONTAINER", Situation: "INDOOR"}}, Sensor{ID: "s", Name: "Pot", PlantID: "p", DryBelow: dry, WetAbove: 65, Readings: probe(pct+1, pct, 48)})
		in.Now = time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
		r := Analyze(in)
		return r.Outlooks[0], r.Soil[0]
	}
	if o, s := at("Golden Barrel Cactus", 24, 30); o.State == WaterNow || s.State != "GOOD" || s.DryLine != 12 {
		t.Fatalf("%+v %+v", o, s)
	}
	if o, _ := at("Golden Barrel Cactus", 50, 30); o.State != TooWet {
		t.Fatalf("%+v", o)
	}
	if o, _ := at("Boston Fern", 33, 30); o.State != WaterNow || !strings.Contains(o.Reason, "thirsty") {
		t.Fatalf("%+v", o)
	}
	if o, s := at("Golden Barrel Cactus", 24, 28); o.State != WaterNow || s.DryLine != 28 {
		t.Fatalf("the gardener's own line must win: %+v", o)
	}
}

func TestHardyPlantsAreNotAlarmed(t *testing.T) {
	in := base(week(0, 1, 9, 1), []Plant{{ID: "a", Name: "Apple", Placement: "GROUND", Situation: "OUTDOOR"}, {ID: "b", Name: "Sugar maple", Placement: "GROUND", Situation: "OUTDOOR"}, {ID: "c", Name: "Lavender", Placement: "GROUND", Situation: "OUTDOOR"}})
	if s := find(Analyze(in), "FROST"); s == nil || s.Severity == Act || strings.Contains(s.Detail, "Bring in") {
		t.Fatalf("%+v", s)
	}
}

func TestUrgentPhotoFindingOutlivesALaterPhoto(t *testing.T) {
	check := func(id, verdict string, days int) PhotoCheck {
		return PhotoCheck{ID: id, PlantID: "p", PlantName: "Fig", State: "READY", Verdict: verdict, CreatedAt: noon.AddDate(0, 0, -days), Result: PhotoResult{Headline: "Scale on the stem"}}
	}
	if got := speaking([]PhotoCheck{check("2", "UNCLEAR", 0), check("1", "ACT", 1)}, noon); len(got) != 1 || got[0].ID != "1" || got[0].NewerLooksWell {
		t.Fatalf("%+v", got)
	}
	got := speaking([]PhotoCheck{check("2", "HEALTHY", 0), check("1", "ACT", 1)}, noon)
	if len(got) != 1 || !got[0].NewerLooksWell {
		t.Fatalf("%+v", got)
	}
	in := base(week(1, 1, 25, 15), nil)
	in.Photos = got
	if s := find(Analyze(in), "PHOTO"); s == nil || s.Severity != Watch || !strings.Contains(s.Detail, "healthy") {
		t.Fatalf("%+v", s)
	}
	handled := check("1", "ACT", 1)
	handled.Dismissed = true
	if got := speaking([]PhotoCheck{handled, check("0", "ACT", 3)}, noon); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if got := speaking([]PhotoCheck{check("2", "HEALTHY", 0), check("1", "WATCH", 1)}, noon); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
