package garden

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
)

// What a plant needs, from the gardener's choice first and its name second.
// The name only ever sets a starting point that the gardener can change.

const (
	NeedLow, NeedMedium, NeedHigh = "LOW", "MEDIUM", "HIGH"
)

var (
	thriftyWords = words("succulent cactus cacti aloe agave sedum echeveria haworthia crassula jade yucca opuntia sansevieria zamioculcas portulaca lavender lavandula rosemary rosmarinus thyme thymus sage oregano origanum olive olea")
	thirstyWords = words("fern hydrangea tomato lycopersicum basil ocimum cucumber cucumis squash zucchini cucurbita melon watermelon lettuce lactuca celery mint mentha impatiens strawberry fragaria blueberry vaccinium calathea spathiphyllum papyrus")
	aridWords    = words("succulent cactus cacti aloe agave sedum echeveria haworthia crassula jade yucca opuntia sansevieria zamioculcas portulaca")
	hardyWords   = words("apple malus pear pyrus plum cherry prunus maple acer oak quercus birch betula beech fagus pine pinus spruce picea fir abies juniper juniperus larch hornbeam hawthorn crataegus rowan willow salix lilac syringa rose rosa lavender lavandula raspberry blackberry rubus blueberry vaccinium currant gooseberry ribes strawberry fragaria hosta peony paeonia hydrangea viburnum boxwood buxus holly ilex ivy hedera heather calluna daylily hemerocallis iris daffodil narcissus tulip tulipa crocus snowdrop allium chive chives garlic thyme thymus sage mint mentha oregano rhubarb asparagus kale leek sedum sempervivum echinacea rudbeckia yarrow achillea clematis honeysuckle lonicera wisteria forsythia tilia linden melissa")
	tenderWords  = words("citrus lemon lime orange mandarin grapefruit kumquat satsuma tomato lycopersicum pepper capsicum basil ocimum cucumber cucumis squash zucchini cucurbita melon watermelon eggplant banana musa mango mangifera papaya avocado persea bougainvillea plumeria begonia impatiens coleus philodendron monstera orchid calathea spathiphyllum pothos aloe jade crassula")
)

func words(list string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(list) {
		out[w] = true
	}
	return out
}

// Common names that borrow a tender or thirsty plant's word without being one.
var borrowed = strings.NewReplacer("lemon balm", "melissa", "lemon thyme", "thyme", "lemon verbena", "verbena", "lime basil", "basil", "mock orange", "philadelphus", "orange blossom", "", "hardy banana", "", "hardy orange", "", "trifoliate orange", "", "hardy begonia", "", "jade plant", "jade", "fern leaf", "", "asparagus fern", "", "lime tree", "tilia", "sugar apple", "mango", "custard apple", "mango", "rose apple", "mango", "desert rose", "aloe", "norfolk island pine", "mango", "norfolk pine", "mango", "pineapple", "banana", "mexican sage", "basil", "swedish ivy", "coleus", "prickly pear", "opuntia", "rose of sharon", "rose", "christmas cactus", "calathea", "thanksgiving cactus", "calathea", "easter cactus", "calathea")

func named(p Plant, list map[string]bool) bool {
	text := borrowed.Replace(strings.ToLower(p.Name + " " + p.Cultivar + " " + p.ScientificName))
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if list[w] || list[strings.TrimSuffix(w, "s")] || list[strings.TrimSuffix(w, "es")] {
			return true
		}
	}
	return false
}

func waterNeed(p Plant) string {
	switch {
	case p.NeedSet != "":
		return p.NeedSet
	case named(p, thriftyWords):
		return NeedLow
	case p.Category == "STRAWBERRY" || named(p, thirstyWords):
		return NeedHigh
	}
	return NeedMedium
}

// tender is nil when nothing says how a plant takes frost.
func tender(p Plant) *bool {
	if p.TenderSet != nil {
		return p.TenderSet
	}
	if p.Category == "CITRUS" || named(p, tenderWords) {
		yes := true
		return &yes
	}
	if named(p, hardyWords) {
		no := false
		return &no
	}
	return nil
}

// arid plants store water and rot sooner than they wilt.
func arid(p Plant) bool { return waterNeed(p) == NeedLow && named(p, aridWords) }

const defaultDry, defaultWet = 30, 65

// linesFor adapts a probe still on the default lines to what grows there. A
// bed follows its thirstiest plant. Lines the gardener moved are theirs.
func linesFor(s Sensor, plants []Plant, season string) (int, int) {
	dry, wet, seen := 0, 0, false
	for _, p := range plants {
		if p.ID != s.PlantID && (s.PlantID != "" || s.LocationID == "" || p.LocationID != s.LocationID) {
			continue
		}
		d, w := defaultDry, defaultWet
		switch {
		case arid(p) && season == "WINTER":
			d = 8
		case arid(p):
			d = 12
		case waterNeed(p) == NeedLow:
			d = 20
		case waterNeed(p) == NeedHigh:
			d = 35
		}
		if arid(p) && p.Placement == "CONTAINER" {
			w = 45
		}
		dry, wet, seen = max(dry, d), max(wet, w), true
	}
	if !seen || s.DryBelow != defaultDry {
		dry = s.DryBelow
	}
	if !seen || s.WetAbove != defaultWet || dry >= wet {
		wet = s.WetAbove
	}
	return dry, wet
}

// lineFor says why a line is not the usual one.
func lineFor(p Plant, line int) string {
	switch {
	case arid(p) && line < 20:
		return " for a succulent"
	case waterNeed(p) == NeedLow && line == 20:
		return " for a drought-tolerant plant"
	case waterNeed(p) == NeedHigh && line == 35:
		return " for a thirsty plant"
	}
	return ""
}

func seasonNow(in Input) string {
	season, _ := Season(in.Latitude, in.Now.In(in.Zone))
	return season
}

// tolerance is how much net evaporation a plant shrugs off before its soil is
// worth checking, and words for what it was based on. A pot's usable depth
// grows with the cube root of its volume; 15 litres is the reference.
func tolerance(p Plant, season string) (float64, string) {
	limit, where := groundMM, "in the ground"
	if p.Placement == "CONTAINER" {
		limit, where = containerMM, "in a container"
		if p.PotLiters != nil && *p.PotLiters > 0 {
			size := math.Min(2, math.Max(0.5, math.Cbrt(*p.PotLiters/15)))
			limit *= size
			if size < 0.8 {
				where = "in a small pot"
			} else if size > 1.25 {
				where = "in a large pot"
			}
		}
	}
	if arid(p) {
		if season == "WINTER" {
			return limit * 6, "a resting succulent " + where
		}
		return limit * 3, "a succulent " + where
	}
	switch waterNeed(p) {
	case NeedLow:
		return limit * 1.7, "a drought-tolerant plant " + where
	case NeedHigh:
		return limit * 0.7, "a thirsty plant " + where
	}
	return limit, "a plant " + where
}

// seasonalUse scales evaporation to what plants actually draw: leafless and
// resting plants use far less than the reference crop.
func seasonalUse(lat *float64, day string) float64 {
	at, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return 1
	}
	switch season, _ := Season(lat, at); season {
	case "WINTER":
		return 0.6
	case "SPRING", "AUTUMN":
		return 0.85
	}
	return 1
}

// watered settles the hours after a watering, when the probe still shows the
// soil as it was. It reports whether it decided the outlook.
func watered(p Plant, s *Sensor, v Soil, in Input, o *Outlook) bool {
	if p.LastWater == nil || p.LastWater.After(in.Now.Add(time.Minute)) {
		return false
	}
	since, clock := in.Now.Sub(*p.LastWater), p.LastWater.In(in.Zone).Format("3:04 PM")
	if v.State == "WET" && since < drainTime {
		o.State = WaterOK
		o.Reason = fmt.Sprintf("Soil is at %.0f%% after you watered at %s. That is normal while it drains; it should settle by tomorrow.", *v.Pct, clock)
		return true
	}
	if v.State != "DRY" {
		return false
	}
	if since < soakTime {
		o.State = Watered
		o.Reason = fmt.Sprintf("You watered at %s. The probe still reads %.0f%% and usually needs a few hours to show it.", clock, *v.Pct)
		return true
	}
	if since > 24*time.Hour {
		return false
	}
	before, top := math.NaN(), *v.Pct
	for _, r := range s.Readings {
		if !r.At.After(p.LastWater.Add(10 * time.Minute)) {
			before = r.Pct
		} else {
			top = math.Max(top, r.Pct)
		}
	}
	if math.IsNaN(before) {
		return false
	}
	if top-before < 3 {
		o.State = CheckSoil
		o.Reason = fmt.Sprintf("You watered at %s, but the probe barely moved (%.0f%% to %.0f%%). The water may have run past the roots, or the probe has poor contact. Feel the soil beside it.", clock, before, top)
		return true
	}
	o.State = WaterNow
	o.Reason = fmt.Sprintf("Your last watering lifted the probe from %.0f%% to %.0f%%, but it is at %.0f%% now, below the %d%% dry line. Give it a longer, slower soak.", before, top, *v.Pct, s.DryBelow)
	return true
}

// lowAhead is the coldest it still gets on a forecast day. For today only the
// remaining hours count: a frost that has passed is no longer a warning.
func lowAhead(d Day, isToday bool, now time.Time) (*float64, int) {
	from := 0
	if isToday {
		from = now.Hour()
	}
	var low *float64
	at := -1
	known := false
	for h := 0; h < len(d.Hourly); h++ {
		if d.Hourly[h] == nil {
			continue
		}
		known = true
		if h >= from && (low == nil || *d.Hourly[h] < *low) {
			low, at = d.Hourly[h], h
		}
	}
	if known && isToday {
		return low, at
	}
	if isToday && now.Hour() >= 10 { // lows fall around dawn
		return nil, -1
	}
	return d.Low, at
}

// frostSignal warns about the soonest frost, because that is the one to act
// on, and names a colder night behind it.
func frostSignal(in Input, past, ahead []Day, exposed []string, u units) *Signal {
	now := in.Now.In(in.Zone)
	first, firstLow, firstHour := -1, 0.0, -1
	coldest, coldestLow := -1, 0.0
	for i, d := range ahead {
		low, hour := lowAhead(d, i == 0, now)
		if low == nil || *low > in.Limits.Frost {
			continue
		}
		if first < 0 {
			first, firstLow, firstHour = i, *low, hour
		}
		if coldest < 0 || *low < coldestLow {
			coldest, coldestLow = i, *low
		}
	}
	if first < 0 {
		return nil
	}
	day := ahead[first]
	when := dayName(day.Date, in)
	if first > 0 && firstHour >= 0 && firstHour < 9 && when == "tomorrow" {
		when = "early tomorrow"
	} else if first == 0 && firstHour >= 18 {
		when = "tonight"
	}
	g := Signal{Key: "frost:" + day.Date, Kind: "FROST", Severity: Watch, Title: "Frost risk " + when, Day: day.Date}
	hard := firstLow <= hardFrostC
	if hard {
		g.Title = "Hard freeze possible " + when
	}
	risky, hardy := []string{}, 0
	for _, p := range in.Plants {
		if p.Situation == "INDOOR" {
			continue
		}
		t := tender(p)
		if t != nil && !*t {
			hardy++
			continue
		}
		g.PlantIDs = append(g.PlantIDs, p.ID)
		if t != nil {
			risky = append(risky, p.Name)
		}
	}
	if first <= 2 {
		g.Severity = Act
	}
	allHardy := len(exposed) > 0 && hardy == len(exposed)
	switch {
	case allHardy && seasonNow(in) == "SPRING":
		g.Severity, g.PlantIDs = Watch, exposed
		g.Detail = fmt.Sprintf("Low near %s. Your plants outside are frost-hardy, but open blossom and soft new growth are not. Cover them overnight if they are out.", u.temp(firstLow))
	case allHardy && !hard:
		g.Severity, g.PlantIDs = Info, exposed
		g.Detail = fmt.Sprintf("Low near %s. Everything outside is frost-hardy, so there is nothing to bring in.", u.temp(firstLow))
	case allHardy:
		g.Severity, g.PlantIDs = Watch, exposed
		g.Detail = fmt.Sprintf("Low near %s. Your plants are frost-hardy, but roots in pots freeze sooner. Group containers and mulch.", u.temp(firstLow))
	case len(risky) > 0:
		g.Detail = fmt.Sprintf("Low near %s. Most at risk: %s. Bring in or cover tender plants, and water dry soil earlier in the day.", u.temp(firstLow), nameList(risky, 4))
	default:
		g.Detail = fmt.Sprintf("Low near %s. Bring in tender containers, cover what stays out, and water dry soil earlier in the day.", u.temp(firstLow))
	}
	if coldest != first {
		g.Detail += fmt.Sprintf(" The coldest night looks to be %s, near %s.", strings.TrimPrefix(dayName(ahead[coldest].Date, in), "on "), u.temp(coldestLow))
	}
	// The night before was already frosty and this one is no worse.
	var prior *float64
	if first > 0 {
		prior = ahead[first-1].Low
	} else if len(past) > 0 {
		prior = past[len(past)-1].Low
	}
	if prior != nil && *prior <= in.Limits.Frost && firstLow > *prior-3 && (!hard || *prior <= hardFrostC) {
		g.Repeat = true
	}
	return &g
}

func nameList(names []string, most int) string {
	if len(names) > most {
		return strings.Join(names[:most], ", ") + fmt.Sprintf(" and %d more", len(names)-most)
	}
	if len(names) > 1 {
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	return strings.Join(names, "")
}

func batteryText(s Sensor) string {
	switch {
	case s.BatteryVolts != nil:
		return fmt.Sprintf("The cell reads %.1f V.", *s.BatteryVolts)
	case s.BatteryPct != nil:
		return fmt.Sprintf("The battery is at %d%%.", *s.BatteryPct)
	}
	return "Home Assistant reports the battery as low."
}

// speaking picks what each plant's photos still have to say, newest first. An
// unclear photo says nothing about the plant, so it hides nothing. An urgent
// finding stays until it is marked handled or a newer finding replaces it; a
// healthy-looking photo afterwards only softens it.
func speaking(checks []PhotoCheck, now time.Time) []PhotoFinding {
	out := []PhotoFinding{}
	done, well := map[string]bool{}, map[string]bool{}
	for _, c := range checks {
		if c.State != "READY" || c.Verdict == "UNCLEAR" || done[c.PlantID] {
			continue
		}
		if c.Verdict == "HEALTHY" {
			well[c.PlantID] = true
			continue
		}
		if well[c.PlantID] && c.Verdict != "ACT" {
			done[c.PlantID] = true
			continue
		}
		done[c.PlantID] = true
		if c.Dismissed || now.Sub(c.CreatedAt) > 14*24*time.Hour {
			continue
		}
		out = append(out, PhotoFinding{ID: c.ID, PlantID: c.PlantID, PlantName: c.PlantName, Verdict: c.Verdict, Headline: c.Result.Headline, At: c.CreatedAt, NewerLooksWell: well[c.PlantID]})
	}
	return out
}
