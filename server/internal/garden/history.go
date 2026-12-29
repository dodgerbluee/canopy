package garden

import (
	"fmt"
	"math"
	"time"
)

// SoilWeek is one probe-week. Ago 0 is the last seven days.
type SoilWeek struct {
	Ago, Days       int
	Mean, Low, High float64
}

// History is the long view: months of soil, watering and weather, already
// condensed so a small local model can read it.
type History struct {
	Soil    map[string][]SoilWeek // by sensor, newest first
	Watered map[string][]string   // by plant, distinct local days, oldest first
	Days    []Day                 // up to 60 observed days, oldest first
}

const trendDays = 30

// trends compares the last month with the one before. Each needs enough data
// on both sides, so a new garden stays quiet instead of guessing.
func trends(in Input, u units) []Signal {
	out := []Signal{}
	add := func(key, title, detail string, plants []string, sensor string) {
		out = append(out, Signal{Key: "trend:" + key, Kind: "TREND", Severity: Info, Title: title, Detail: detail, PlantIDs: plants, SensorID: sensor})
	}
	for _, s := range in.Sensors {
		now, before, n := 0.0, 0.0, 0
		recent := false
		for _, w := range in.History.Soil[s.ID] {
			switch {
			case w.Ago == 0 && w.Days >= 4:
				now, recent = w.Mean, true
			case w.Ago >= 3 && w.Ago <= 6 && w.Days >= 4:
				before += w.Mean
				n++
			}
		}
		if !recent || n < 2 {
			continue
		}
		before /= float64(n)
		if d := now - before; math.Abs(d) >= 8 {
			way := "wetter"
			if d < 0 {
				way = "drier"
			}
			ids := []string{}
			if s.PlantID != "" {
				ids = append(ids, s.PlantID)
			}
			add("soil:"+s.ID, fmt.Sprintf("%s is running %s than a month ago", s.Name, way), fmt.Sprintf("It averaged %.0f%% over the last week, against %.0f%% about a month earlier.", now, before), ids, s.ID)
		}
	}
	today := in.Now.In(in.Zone)
	since := func(days int) string { return today.AddDate(0, 0, -days).Format(time.DateOnly) }
	for _, p := range in.Plants {
		recent, before := 0, 0
		for _, d := range in.History.Watered[p.ID] {
			if d > since(trendDays) {
				recent++
			} else if d > since(2*trendDays) {
				before++
			}
		}
		if recent < 3 || before < 3 {
			continue
		}
		if ratio := float64(recent) / float64(before); ratio >= 1.4 || ratio <= 0.65 {
			way := "more"
			if ratio < 1 {
				way = "less"
			}
			add("water:"+p.ID, fmt.Sprintf("You are watering %s %s often", p.Name, way), fmt.Sprintf("%d days in the last month, against %d the month before.", recent, before), []string{p.ID}, "")
		}
	}
	recent, before := monthOf(in.History.Days, since(trendDays), "9999"), monthOf(in.History.Days, since(2*trendDays), since(trendDays))
	if recent.days >= 25 && before.days >= 25 {
		warm, dry := recent.high-before.high, recent.rain-before.rain
		if math.Abs(warm) >= 3 {
			way := "warmer"
			if warm < 0 {
				way = "cooler"
			}
			add("temperature", "The last month ran "+way+" than the one before", fmt.Sprintf("Average highs moved from %s to %s.", u.temp(before.high), u.temp(recent.high)), nil, "")
		}
		if math.Abs(dry) >= 25 && math.Max(recent.rain, before.rain) >= 1.5*math.Min(recent.rain, before.rain) {
			way := "wetter"
			if dry < 0 {
				way = "drier"
			}
			add("rain", "The last month was "+way+" than the one before", fmt.Sprintf("%s of rain, against %s.", u.rain(recent.rain), u.rain(before.rain)), nil, "")
		}
	}
	return out
}

type month struct {
	days       int
	high, rain float64
}

func monthOf(days []Day, after, until string) month {
	m := month{}
	for _, d := range days {
		if d.Date > after && d.Date <= until && d.High != nil && d.Rain != nil {
			m.days++
			m.high += *d.High
			m.rain += *d.Rain
		}
	}
	if m.days > 0 {
		m.high /= float64(m.days)
	}
	return m
}

// rhythm says how often a plant was watered in each season of the past year,
// for the model to compare with. Seasons with under three waterings are left
// out: two dates are not a habit.
func rhythm(dates []string, lat *float64) map[string]float64 {
	type span struct {
		first, last time.Time
		n           int
	}
	spans := map[string]*span{}
	for _, v := range dates {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			continue
		}
		season, _ := Season(lat, t)
		if season == "" {
			season = "YEAR"
		}
		s := spans[season]
		// The same season a year on starts afresh.
		if s == nil || t.Sub(s.last) > 120*24*time.Hour {
			s = &span{first: t}
			spans[season] = s
		}
		s.last = t
		s.n++
	}
	out := map[string]float64{}
	for season, s := range spans {
		if s.n >= 3 {
			out[season] = round1(s.last.Sub(s.first).Hours() / 24 / float64(s.n-1))
		}
	}
	return out
}
