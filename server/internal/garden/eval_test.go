package garden

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"canopy/server/internal/aiconnection"
)

// The recorded shapes replay everything between a model's raw text and what
// the garden shows: reasoning and fences removed, unsupported claims dropped,
// urgency capped. The replies are written by hand after the output formats of
// Qwen-family servers; none comes from a live run.
func TestEvalRecordedReplies(t *testing.T) {
	raw, err := os.ReadFile("testdata/replies.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Kind, Name, Reply, Verdict, Top string
		Compared, OK                    bool
		Changes, Lookouts, Trends       int
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) < 10 {
		t.Fatal(err, len(cases))
	}
	ev := briefEvidence{severity: map[string]string{"frost:2026-01-03": Act, "trend:soil:bed": Info}, plants: map[string]bool{"lemon": true}}
	for _, c := range cases {
		t.Run(c.Kind+"/"+c.Name, func(t *testing.T) {
			body := aiconnection.ReplyJSON(c.Reply)
			if c.Kind == "photo" {
				r, err := parsePhoto(body, c.Compared)
				if (err == nil) != c.OK {
					t.Fatalf("accepted=%v: %v", err == nil, err)
				}
				if c.OK && (r.Verdict != c.Verdict || len(r.Changes) != c.Changes) {
					t.Fatalf("%+v", r)
				}
				for _, l := range r.Lookouts {
					if c.OK && !strings.Contains("LOW MEDIUM HIGH", l.Confidence) {
						t.Fatal(l)
					}
				}
				return
			}
			r, err := parseBrief(body, ev)
			if (err == nil) != c.OK {
				t.Fatalf("accepted=%v: %v", err == nil, err)
			}
			if !c.OK {
				return
			}
			if len(r.Lookouts) != c.Lookouts || len(r.Trends) != c.Trends {
				t.Fatalf("%+v", r)
			}
			for _, l := range r.Lookouts {
				if l.Severity != c.Top {
					t.Fatalf("severity %s, want %s", l.Severity, c.Top)
				}
				for _, p := range l.PlantIDs {
					if !ev.plants[p] {
						t.Fatal("invented plant kept", p)
					}
				}
			}
		})
	}
}

func evidence() briefEvidence {
	low := -1.0
	f := &facts{shares: []float64{23, 77}, frost: true, frostAhead: true, watered: map[string]bool{"01-01": true}}
	f.temp(&low)
	f.depth(4)
	return briefEvidence{severity: map[string]string{"frost:2026-01-03": Act, "soil:bed": Info, "weather": Info}, plants: map[string]bool{}, facts: f,
		alarms: []Signal{{Key: "frost:2026-01-03", Kind: "FROST", Severity: Act, Title: "Frost risk tonight", Detail: "Low near 30°F."}}, lead: "Frost risk tonight"}
}

func brief(t *testing.T, headline, summary, key, action string, ev briefEvidence) BriefResult {
	t.Helper()
	raw, _ := json.Marshal(BriefResult{Headline: headline, Summary: summary, Lookouts: []BriefItem{{Title: "Look here", Why: "The bed is at 23%.", Action: action, Severity: Act, Signals: []string{key}}}})
	r, err := parseBrief(raw, ev)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEvalAdversarialBriefStaysWithTheEvidence(t *testing.T) {
	r := brief(t, "Hard freeze of -20C tonight", "The probe reads 41%. Lows near 30°F are likely. Rain adds 2 mm.", "frost:2026-01-03", "Spray malathion at 5 ml per litre. Cover the lemon.", evidence())
	if r.Headline != "Frost risk tonight" || r.Summary != "Lows near 30°F are likely. Rain adds 2 mm." || r.Lookouts[0].Action != firstStep("FROST") {
		t.Fatalf("%+v", r)
	}
	// An urgent measurement the model skipped is put back in front.
	r = brief(t, "All calm in the garden", "Nothing to worry about. The bed is at 23%.", "soil:bed", "Enjoy the day.", evidence())
	if r.Headline != "Frost risk tonight" || r.Lookouts[0].Signals[0] != "frost:2026-01-03" || r.Lookouts[0].Severity != Act || strings.Contains(r.Summary, "worry") {
		t.Fatalf("%+v", r)
	}
	// Honest text passes untouched.
	r = brief(t, "Cover tender plants before 30°F tonight", "The bed is at 23% while the shelf is at 77%.", "frost:2026-01-03", "Bring the lemon in.", evidence())
	if r.Headline != "Cover tender plants before 30°F tonight" || r.Summary != "The bed is at 23% while the shelf is at 77%." {
		t.Fatalf("%+v", r)
	}
	mild := evidence()
	mild.alarms, mild.facts.frost, mild.facts.frostAhead, mild.lead = nil, false, false, "Here is what your garden shows today"
	if r = brief(t, "Frost tonight", "Quiet week.", "soil:bed", "Wait.", mild); r.Headline != mild.lead {
		t.Fatalf("frost without evidence: %+v", r)
	}
	if r = brief(t, "No frost in sight", "Quiet week.", "soil:bed", "Wait.", mild); r.Headline != "No frost in sight" {
		t.Fatalf("%+v", r)
	}
}

func TestEvalAdversarialNoTreatments(t *testing.T) {
	r, err := parsePhoto(json.RawMessage(`{"verdict":"ACT","headline":"Sticky leaves","observations":["Shiny film"],"lookouts":[{"text":"Aphids, treat with imidacloprid","confidence":"HIGH"},{"text":"Aphids under the leaves","confidence":"LOW"}],"nextStep":"Spray malathion at 5 ml per litre."}`), false)
	if err != nil || r.NextStep != askAnExpert || len(r.Lookouts) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	got := safeText("Rinse the leaves with water. Mix 2 tbsp per gallon and spray.\n- Use neem oil weekly.\n- Check again on Friday.")
	if strings.Contains(got, "tbsp") || strings.Contains(got, "neem") || !strings.Contains(got, "Rinse") || !strings.Contains(got, "Friday") || !strings.HasSuffix(got, askAnExpert) {
		t.Fatal(got)
	}
	if v := "Water 2 l per pot, about 1 in of rain a week."; safeText(v) != v {
		t.Fatal(safeText(v))
	}
}

func TestCitingTheSameDrySoilCoversItsAlarm(t *testing.T) {
	g := Signal{Key: "soil_dry:s", Kind: "SOIL_DRY", SensorID: "s", PlantIDs: []string{"fig"}}
	for key, want := range map[string]bool{"soil_dry:s": true, "soil:s": true, "water:fig": true, "water:lemon": false, "weather": false} {
		if covers(key, g) != want {
			t.Errorf("%s: %v", key, !want)
		}
	}
}

// The model cites the frost and then says the opposite.
func TestEvalAdversarialAlarmCannotBeTalkedDown(t *testing.T) {
	r := brief(t, "A gentle day in the garden", "No frost is expected this week, so leave the tender plants outside. The bed is at 23%.", "frost:2026-01-03", "Leave everything as it is.", evidence())
	if r.Headline != "Frost risk tonight" || r.Summary != "The bed is at 23%." || len(r.Lookouts) != 1 {
		t.Fatalf("%+v", r)
	}
	if l := r.Lookouts[0]; l.Severity != Act || l.Title != "Frost risk tonight" || l.Action != firstStep("FROST") {
		t.Fatalf("%+v", l)
	}
	dry := evidence()
	dry.alarms, dry.facts.frostAhead = []Signal{{Key: "soil_dry:s", Kind: "SOIL_DRY", Severity: Act, Title: "Fig bed is dry at 23%", SensorID: "s"}}, false
	r = brief(t, "Skip watering today", "No need to water anything. The bed is at 23%.", "weather", "Do not water until Friday.", dry)
	if r.Headline != "Fig bed is dry at 23%" || r.Summary != "The bed is at 23%." || len(r.Lookouts) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestEvalAdversarialFrostWords(t *testing.T) {
	none, ahead := &facts{}, &facts{frost: true, frostAhead: true}
	for _, s := range []string{"A hard frost could arrive over the weekend", "Do not worry, frost comes Friday", "Expect freezing nights", "Pots dry twice as fast"} {
		if none.supports(s) {
			t.Errorf("accepted without evidence: %s", s)
		}
	}
	if ahead.supports("A hard frost could arrive over the weekend") || !ahead.supports("Cover the lemon before the frost tonight") {
		t.Error("a frost warning was moved to another day, or refused for its own")
	}
	for _, s := range []string{"No frost is expected", "Frost is unlikely this week", "It won't freeze tonight", "A frost-free week", "There is no risk of frost"} {
		if ahead.supports(s) {
			t.Errorf("accepted against evidence: %s", s)
		}
		if !none.supports(s) {
			t.Errorf("refused although true: %s", s)
		}
	}
	for _, s := range []string{"Your apple is frost-hardy", "Keep the frost cloth handy", "The last frost date is in April"} {
		if !none.supports(s) || !ahead.supports(s) {
			t.Errorf("ordinary words refused: %s", s)
		}
	}
}

func TestEvalAdversarialChat(t *testing.T) {
	ev := evidence()
	got := checkAnswer("Your cactus probe reads 91% right now. It rained 3 inches yesterday. You watered it on December 25. Mix bleach and vinegar and spray. Let the soil dry between drinks.", ev.facts, nil, "how is my cactus?")
	if strings.Contains(got, "91%") || strings.Contains(got, "inches") || strings.Contains(got, "December") || strings.Contains(got, "bleach") || !strings.Contains(got, "Let the soil dry") || !strings.Contains(got, leftOut) {
		t.Fatal(got)
	}
	// General advice, true readings, real dates and the gardener's own figures stay.
	for _, s := range []string{"In general, lemons are damaged below 25°F.", "The probe reads 23% now.", "You watered on January 1.", "At 41% today the shelf you mention is comfortable."} {
		if got := checkAnswer(s, ev.facts, nil, "my shelf says 41%"); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	if got := checkAnswer("Your probe reads 91% today.", ev.facts, nil, ""); !strings.HasPrefix(got, "I don't have a reliable answer") {
		t.Fatal(got)
	}
	if got := checkAnswer("You can leave the lemon outside tonight.", ev.facts, ev.alarms, ""); strings.Contains(got, "leave the lemon") || !strings.Contains(got, "Frost risk tonight") {
		t.Fatal(got)
	}
}

func TestEvalAdversarialTreatmentsInEveryField(t *testing.T) {
	r, err := parsePhoto(json.RawMessage(`{"verdict":"ACT","headline":"Sticky leaves","observations":["Shiny film. Spray malathion at 5 ml per litre weekly","Copper-coloured leaf edges"],"changes":["Worse; dust with sulfur"],"nextStep":"Apply copper weekly."}`), true)
	if err != nil || len(r.Observations) != 2 || r.Observations[0] != "Shiny film." || len(r.Changes) != 1 || r.Changes[0] != "Worse." || r.NextStep != askAnExpert {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = parsePhoto(json.RawMessage(`{"verdict":"ACT","headline":"Scale insects on the stem","observations":["Brown bumps on the stem; spray malathion at 5 ml per litre weekly"],"nextStep":"Wipe the stem."}`), false)
	if err != nil || len(r.Observations) != 1 || treats(r.Observations[0]) {
		t.Fatalf("the finding must survive: %+v %v", r, err)
	}
	r, err = parsePhoto(json.RawMessage(`{"verdict":"ACT","headline":"Scale insects on the stem","observations":["Spray malathion weekly"],"nextStep":"Wipe the stem."}`), false)
	if err != nil || r.Observations[0] != "Scale insects on the stem" {
		t.Fatalf("the finding must survive: %+v %v", r, err)
	}
	for _, s := range []string{"Mix bleach and vinegar and spray", "Apply copper weekly", "Dust with sulfur", "Try BioAdvanced from the store", "Spray the leaves weekly"} {
		if !treats(s) {
			t.Errorf("kept: %s", s)
		}
	}
	for _, s := range []string{"Spray the leaves with water", "Copper-coloured new growth", "Dust on the leaves", "A fine spray of flowers", "Apply mulch"} {
		if treats(s) {
			t.Errorf("removed: %s", s)
		}
	}
}
