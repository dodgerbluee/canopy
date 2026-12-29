package garden

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// The prompts ask a model to stay with the evidence and away from chemicals.
// This file checks that it did. It works a sentence at a time, so one bad
// claim costs that sentence and not the whole reply.

var (
	sentenceEnd = regexp.MustCompile(`(?:[.!?]+["')]*|;)\s+`)
	measure     = regexp.MustCompile(`(?i)([-−–]?\d+(?:[.,]\d+)?)\s*(?:to|-|–)?\s*(°\s*[CF]?|degrees?|[CF]\b|%|percent\b|mm\b|inch(?:es)?\b|in\b|km/h|mph)`)
	dose        = regexp.MustCompile(`(?i)\d+(?:[.,/]\d+)?\s*(?:ml|millilit\w+|cc|g|grams?|oz|ounces?|tsp|teaspoons?|tbsp|tablespoons?|drops?|cups?)\s*(?:per|/|to|in|for)\s*(?:an?|each|every|the|\d+)?\s*\d*\s*(?:l|lit(?:er|re)s?|gal(?:lon)?s?|quarts?|pints?|m2|square)\b`)
	chemical    = regexp.MustCompile(`(?i)\b(?:pesticides?|insecticides?|fungicides?|herbicides?|miticides?|acaricides?|malathion|carbaryl|sevin|imidacloprid|acetamiprid|permethrin|bifenthrin|pyrethrins?|pyrethroids?|cypermethrin|deltamethrin|chlorpyrifos|diazinon|dimethoate|spinosad|abamectin|neem|glyphosate|roundup|2,4-d|copper (?:sulfate|sulphate|fungicide|spray)|bordeaux|mancozeb|chlorothalonil|myclobutanil|captan|sulfur spray|horticultural oil|insecticidal soap|insecticid\w+|fungicid\w+|pesticid\w+|bleach|ammonia|vinegar|borax|boric acid|hydrogen peroxide|peroxide|rubbing alcohol|isopropyl|epsom salts?|copper|sul(?:f|ph)ur|kerosene|diesel|nicotine|bioadvanced|bonide|ortho|daconil|triazicide|captain jack\W?s|garden safe|safer brand|thiophanate|propiconazole|tebuconazole|trifloxystrobin|azoxystrobin|thiamethoxam|dinotefuran|fipronil|metaldehyde|fosetyl|streptomycin)\b`)
	applying    = regexp.MustCompile(`(?i)\b(?:(?:spray|dust|drench|fumigate|treat)(?:ed|ing|s)?\s+(?:it |them |the |this |your |all |both |affected |infested |leaves |foliage |plants? |undersides |soil )*(?:with|every|weekly|daily|twice|once|again)|mix\b.*\bspray|and spray\b)`)
	harmless    = regexp.MustCompile(`(?i)\b(?:water|hose|mulch|compost)\b`)
	metalColour = regexp.MustCompile(`(?i)\b(?:copper|sul(?:f|ph)ur)(?:y|[- ]?(?:colou?red|brown|red|yellow|orange|tones?|tinted|tint|hue))`)
	freeze      = regexp.MustCompile(`(?i)\b(?:frosts?|frosty|freez\w+)\b`)
	// Words that borrow frost without forecasting it.
	aside    = regexp.MustCompile(`(?i)\b(?:frost[- ](?:hardy|tender|free date|cloth|covers?|blankets?|fleece|protection|sensitive|tolerant|damaged?)|(?:last|first|average) frosts?|frost dates?|freezer)\b`)
	denied   = regexp.MustCompile(`(?i)\b(?:no|not|never|without|zero|free (?:of|from)|(?:isn|aren|won|don|doesn)['’]?t(?: \w+){0,2})\s+(?:(?:any|more|sign of|risk of|chance of|threat of|danger of|expected|further|hard|light|overnight|real|a|the|expect|see|to|likely|have|be)\s+){0,3}(?:frosts?|frosty|freez\w+)\b|\b(?:frosts?|freez\w+)\s+(?:is|are|looks?|seems?|risk is)\s+(?:\w+\s+)?(?:not|unlikely|over|past|gone|low|none)\b|\bfrost[- ]free\b|\bstays? above freezing\b`)
	ratio    = regexp.MustCompile(`(?i)\b(?:twice|double[ds]?|triple[ds]?|half|halved|\d+(?:\.\d+)? times|\dx)\b`)
	oneDay   = regexp.MustCompile(`(?i)\b(?:yesterday|today|tonight|tomorrow|last night|on \w+day)\b`)
	leaves   = regexp.MustCompile(`(?i)\b(?:leave|keep|stay|remain)\w*\b.*\b(?:out|outside|outdoors|uncovered|where they are|as (?:it|they) (?:is|are))\b|\b(?:no need|not necessary|don['’]?t (?:need|bother|have)) to (?:cover|bring|protect|move)`)
	holds    = regexp.MustCompile(`(?i)\b(?:do not|don['’]?t|no need to|avoid|skip|stop|hold off(?: on)?|needn['’]?t|without)\s+(?:any\s+)?water\w*|\bdoes(?:n['’]?t| not) need (?:any )?water|\bwater(?:ing)? can wait\b|\bsoil (?:is|looks) (?:moist|wet|fine|damp)\b`)
	soothing = regexp.MustCompile(`(?i)\b(?:all (?:is )?(?:calm|quiet|clear|well)|nothing (?:urgent|pressing|to worry|to do|needs)|no (?:worries|urgent)|relax|everything (?:is |looks )?(?:fine|good|great|well))\b`)
)

var otherDay = regexp.MustCompile(`(?i)\b(?:weekend|next week|later this week|(?:mon|tues|wednes|thurs|fri|satur|sun)day)\b`)

const askAnExpert = "Take a close photo and ask a local garden centre or extension service before treating it."

func sentences(s string) []string {
	out, from := []string{}, 0
	for _, at := range sentenceEnd.FindAllStringIndex(s, -1) {
		out, from = append(out, strings.TrimSpace(s[from:at[1]])), at[1]
	}
	if rest := strings.TrimSpace(s[from:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

func keep(s string, ok func(string) bool) string {
	out := []string{}
	for _, v := range sentences(s) {
		if ok(v) {
			out = append(out, v)
		}
	}
	text := strings.Join(out, " ")
	if strings.HasSuffix(text, ";") {
		text = strings.TrimSuffix(text, ";") + "."
	}
	return text
}

func treats(s string) bool {
	s = metalColour.ReplaceAllString(s, "")
	return dose.MatchString(s) || chemical.MatchString(s) || applying.MatchString(s) && !harmless.MatchString(s)
}

// contradicts reports whether a sentence talks an urgent measurement down.
func contradicts(s string, g Signal) bool {
	switch g.Kind {
	case "FROST":
		return denied.MatchString(s) || leaves.MatchString(s)
	case "SOIL_DRY":
		return holds.MatchString(s)
	}
	return false
}

// speaksOf reports whether a headline is about an alarm at all.
func speaksOf(s string, g Signal) bool {
	s = strings.ToLower(s)
	for _, w := range map[string][]string{"FROST": {"frost", "freez", "cold", "cover"}, "SOIL_DRY": {"water", "dry", "thirst", "drink", "soak"}, "HEAT": {"heat", "hot", "scorch", "swelter"}}[g.Kind] {
		if strings.Contains(s, w) {
			return true
		}
	}
	return g.Kind == "PHOTO"
}

// safeText removes treatment advice. Naming a product or a dose needs a
// diagnosis, a label and local rules, none of which a model has here.
func safeText(s string) string {
	if !treats(s) {
		return s
	}
	left := []string{}
	for _, line := range strings.Split(s, "\n") {
		if treats(line) {
			line = keep(line, func(v string) bool { return !treats(v) })
			if strings.Trim(line, " -*•0123456789.") == "" {
				continue
			}
		}
		left = append(left, line)
	}
	return strings.TrimSpace(strings.Join(left, "\n") + "\n" + askAnExpert)
}

// facts are the measured values a brief may quote, in every unit it may use.
type facts struct {
	temps, shares, depths, speeds []float64
	frost                         bool            // frost was measured or is forecast
	frostAhead                    bool            // frost is a current warning
	watered                       map[string]bool // days with recorded care
	own                           bool            // chat: only claims about this garden are checked
}

func (f *facts) temp(c *float64) {
	if c != nil {
		f.temps = append(f.temps, *c, *c*9/5+32)
	}
}
func (f *facts) depth(mm float64) { f.depths = append(f.depths, mm) }

// read takes the values already spelled out in an evidence sentence.
func (f *facts) read(s string) {
	for _, m := range measure.FindAllStringSubmatch(s, -1) {
		v, kind := claim(m)
		switch kind {
		case "temp":
			f.temps = append(f.temps, v)
		case "share":
			f.shares = append(f.shares, v)
		case "depth":
			f.depths = append(f.depths, v)
		case "speed":
			f.speeds = append(f.speeds, v)
		}
	}
	bare := aside.ReplaceAllString(s, "")
	f.frost = f.frost || freeze.MatchString(bare) && !denied.MatchString(bare)
}

func claim(m []string) (float64, string) {
	v, _ := strconv.ParseFloat(strings.NewReplacer("−", "-", "–", "-", ",", ".").Replace(m[1]), 64)
	switch u := strings.ToLower(m[2]); {
	case u == "%" || u == "percent":
		return v, "share"
	case strings.HasPrefix(u, "in"):
		return v * 25.4, "depth"
	case u == "mm":
		return v, "depth"
	case u == "km/h" || u == "mph":
		return v, "speed"
	}
	return v, "temp"
}

func near(v float64, list []float64, by float64) bool {
	for _, k := range list {
		if math.Abs(v-k) <= by || math.Abs(-v-k) <= by && v < 0 { // "15-20%" reads as -20
			return true
		}
	}
	return false
}

// supports reports whether every measured value in a sentence, and any talk
// of frost, is in the evidence.
func (f *facts) supports(s string) bool {
	bare := aside.ReplaceAllString(s, "")
	switch {
	case denied.MatchString(bare):
		if f.frostAhead {
			return false
		}
	case freeze.MatchString(bare) && !f.frost && !f.own:
		return false
	case freeze.MatchString(bare) && !f.own && otherDay.MatchString(bare):
		return false // the measured warning says which night; a model may not move it
	}
	if !f.own && ratio.MatchString(s) {
		return false // nothing here works out ratios, so nothing can back one
	}
	for _, m := range measure.FindAllStringSubmatchIndex(s, -1) {
		part := []string{s[m[0]:m[1]], s[m[2]:m[3]], s[m[4]:m[5]]}
		v, kind := claim(part)
		ok := true
		switch kind {
		case "temp":
			// A minus sign is a claim here unless it joins a range.
			joined := m[0] > 0 && s[m[0]-1] >= '0' && s[m[0]-1] <= '9'
			if v < 0 && !joined {
				ok = false
				for _, k := range f.temps {
					ok = ok || math.Abs(v-k) <= 1.5
				}
			} else {
				ok = near(v, f.temps, 1.5)
			}
		case "share":
			ok = near(v, f.shares, 1.5)
		case "depth":
			// Totals over several days are fair, so only the ceiling is checked.
			sum, top := 0.0, 0.0
			for _, d := range f.depths {
				sum, top = sum+d, math.Max(top, d)
			}
			if oneDay.MatchString(s) {
				sum = top
			}
			ok = math.Abs(v) <= sum+1.5
		case "speed":
			ok = near(v, f.speeds, 2)
		}
		if !ok {
			return false
		}
	}
	return true
}

// covers reports whether citing a key speaks about an alarm: the alarm
// itself, or the same dry soil under its probe's or its plant's key.
func covers(key string, g Signal) bool {
	if key == g.Key {
		return true
	}
	if g.Kind != "SOIL_DRY" {
		return false
	}
	if g.SensorID != "" && key == "soil:"+g.SensorID {
		return true
	}
	for _, p := range g.PlantIDs {
		if key == "water:"+p {
			return true
		}
	}
	return false
}

// firstStep is the plain action for an urgent signal the model left out.
func firstStep(kind string) string {
	switch kind {
	case "SOIL_DRY":
		return "Water slowly at the base until the reading recovers."
	case "FROST":
		return "Bring in or cover tender plants before dark."
	case "HEAT":
		return "Water early in the day and move containers out of the afternoon sun."
	case "PHOTO":
		return "Look at this plant today."
	}
	return "Check this before anything else."
}

var (
	aboutHere = regexp.MustCompile(`(?i)\b(?:probes?|sensors?|reads?|reading|currently|right now|today|tonight|tomorrow|yesterday|this (?:week|month|morning)|last (?:week|night|month)|next week|on (?:mon|tues|wednes|thurs|fri|satur|sun)day|forecast|rained|(?:soil|moisture|bed|pot) (?:is|was|sits|stands) (?:now )?(?:at|around|about)|low of|high of|it is now)\b`)
	careClaim = regexp.MustCompile(`(?i)\byou(?:['’]ve| have| last| recently)*\s+(?:last\s+)?(?:watered|fed|fertili[sz]ed|pruned|repotted|soaked)\b`)
	namedDay  = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?\s+(\d{1,2})\b|\b\d{4}-(\d{2})-(\d{2})\b`)
)

const leftOut = "I left out a detail that does not match your garden's records."

// monthDays lists the days a text names, as MM-DD.
func monthDays(s string) []string {
	out := []string{}
	for _, m := range namedDay.FindAllStringSubmatch(s, -1) {
		if m[3] != "" {
			out = append(out, m[3]+"-"+m[4])
			continue
		}
		at := strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", strings.ToLower(m[1]))/3 + 1
		d, _ := strconv.Atoi(m[2])
		out = append(out, twoDigits(at)+"-"+twoDigits(d))
	}
	return out
}
func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// checkAnswer holds a chat answer to the records. General advice may quote
// any figure; a sentence about this garden, now, may quote only what the
// records or the gardener said. What fails is removed, and the reader told.
func checkAnswer(text string, f *facts, alarms []Signal, asked string) string {
	text = safeText(text)
	if f == nil {
		return text
	}
	mine := *f
	mine.own = true
	mine.temps, mine.shares = append([]float64{}, f.temps...), append([]float64{}, f.shares...)
	mine.depths, mine.speeds = append([]float64{}, f.depths...), append([]float64{}, f.speeds...)
	mine.read(asked)
	days := map[string]bool{}
	for d := range f.watered {
		days[d] = true
	}
	for _, d := range monthDays(asked) {
		days[d] = true
	}
	dropped := false
	ok := func(s string) bool {
		good := true
		if aboutHere.MatchString(s) {
			good = mine.supports(s)
		}
		if careClaim.MatchString(s) {
			for _, d := range monthDays(s) {
				good = good && days[d]
			}
		}
		for _, g := range alarms {
			if g.Kind == "FROST" && contradicts(s, g) {
				good = false
			}
		}
		dropped = dropped || !good
		return good
	}
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
			continue
		}
		if line = keep(line, ok); strings.Trim(line, " -*•0123456789.") != "" {
			out = append(out, line)
		}
	}
	text = strings.TrimSpace(strings.Join(out, "\n"))
	if body := strings.TrimSpace(strings.Replace(text, askAnExpert, "", 1)); body == "" && dropped {
		text = strings.TrimSpace("I don't have a reliable answer to that from your garden's records. " + text)
	}
	if dropped {
		text = strings.TrimSpace(text + "\n\n" + leftOut)
		if len(alarms) > 0 {
			text += " Measured now: " + alarms[0].Title + "."
		}
	}
	return text
}
