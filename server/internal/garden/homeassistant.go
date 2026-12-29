package garden

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/aiconnection"
)

// Entity is one soil probe Home Assistant offers.
type Entity struct {
	ID, Name string
	Pct      *float64
	Added    bool
	// Likely is false for a moisture reading that probably is not soil.
	Likely bool
}

// notSoil names places and devices whose moisture says nothing about a plant.
var notSoil = regexp.MustCompile(`(?i)(^|[^a-z])(leak|flood|basement|cellar|crawl ?space|attic|air|ambient|humidity|fridge|refrigerator|freezer|dish ?washer|washer|washing|dryer|laundry|toilet|bath|bathroom|shower|sink|boiler|water ?heater|sump|pipe|roof|gutter|carpet|co2|dehumidifier|humidifier)s?([^a-z]|$)`)

// likelySoil decides only what is ticked for the owner. "Soil" in the name wins.
func likelySoil(entityID, name string) bool {
	label := strings.ReplaceAll(entityID+" "+name, "_", " ")
	return strings.Contains(strings.ToLower(label), "soil") || !notSoil.MatchString(label)
}

var entityRe = regexp.MustCompile(`^sensor\.[a-z0-9_]{1,240}$`)

type haClient struct{ transport http.RoundTripper }

// haHome is one Home Assistant: where it is, how to sign in, and the one
// certificate the owner trusts when no public authority vouches for it.
type haHome struct{ base, token, pin string }

type haState struct {
	EntityID     string `json:"entity_id"`
	State        string `json:"state"`
	LastUpdated  string `json:"last_updated"`
	LastReported string `json:"last_reported"`
	LastChanged  string `json:"last_changed"`
	Attributes   struct {
		Name        string `json:"friendly_name"`
		DeviceClass string `json:"device_class"`
		Unit        string `json:"unit_of_measurement"`
	} `json:"attributes"`
}

func normalizeHA(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err == nil && u.Hostname() != "" && u.Path != "" {
		return "", invalid("baseUrl", "Leave out everything after the port. Home Assistant always runs at the top of its address, so a path such as "+clip(u.Path, 40)+" cannot work.")
	}
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || len(raw) > 500 || (u.Scheme != "http" && u.Scheme != "https") {
		return "", invalid("baseUrl", "Enter the address you open Home Assistant at, such as http://192.168.1.20:8123.")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (c *haClient) get(ctx context.Context, home haHome, path string, limit int64, out any) error {
	t := c.transport
	if t == nil {
		// Plain HTTP carries the token in the clear, so it stays on the LAN.
		restricted := aiconnection.RestrictedTransport(strings.HasPrefix(home.base, "http://"))
		if home.pin != "" {
			pin(restricted, home.pin)
		}
		defer restricted.CloseIdleConnections()
		t = restricted
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, home.base+path, nil)
	if err != nil {
		return invalid("baseUrl", "Check the Home Assistant address.")
	}
	req.Header.Set("Authorization", "Bearer "+home.token)
	res, err := (&http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		if p := tlsProblem(err); p != nil {
			return p
		}
		return invalid("baseUrl", "Home Assistant did not answer. Use its IP address (names ending in .local often do not resolve inside Docker), and keep http:// addresses on your own network.")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return invalid("token", "Home Assistant rejected this token. Create a new long-lived access token and paste it here.")
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return invalid("baseUrl", "This address redirects. Enter the final Home Assistant address.")
	case res.StatusCode != http.StatusOK:
		return invalid("baseUrl", "Home Assistant answered with an error ("+strconv.Itoa(res.StatusCode)+"). Check that the address is right.")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(raw)) > limit || json.Unmarshal(raw, out) != nil {
		return invalid("baseUrl", "That address answered, but not like Home Assistant.")
	}
	return nil
}

func percent(v string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || f < 0 || f > 100 {
		return nil
	}
	return &f
}

// moisture lists probes: anything classed as moisture, plus percentage
// sensors whose name says soil, which covers older Ecowitt integrations that
// report soil moisture as humidity.
func (c *haClient) moisture(ctx context.Context, home haHome) ([]Entity, error) {
	var states []haState
	if err := c.get(ctx, home, "/api/states", 32<<20, &states); err != nil {
		return nil, err
	}
	out := []Entity{}
	for _, s := range states {
		if !entityRe.MatchString(s.EntityID) || s.Attributes.Unit != "%" {
			continue
		}
		label := strings.ToLower(s.EntityID + " " + s.Attributes.Name)
		if strings.Contains(label, "battery") || s.Attributes.DeviceClass == "battery" {
			continue
		}
		if s.Attributes.DeviceClass != "moisture" && !strings.Contains(label, "soil") {
			continue
		}
		name := s.Attributes.Name
		if strings.TrimSpace(name) == "" {
			name = s.EntityID
		}
		out = append(out, Entity{ID: s.EntityID, Name: clip(name, 160), Pct: percent(s.State), Likely: likelySoil(s.EntityID, name)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func haTime(values ...string) (time.Time, bool) {
	best := time.Time{}
	for _, v := range values {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil && t.After(best) {
			best = t
		}
	}
	return best, !best.IsZero()
}

// SyncHomeAssistant fills the gap since each probe's last stored reading from
// recorder history, then takes the live state. Canopy or Home Assistant being
// down for a while therefore leaves no hole in the trend.
func (s *Service) SyncHomeAssistant(ctx context.Context, src dbgen.SensorSource) error {
	err := s.syncHA(ctx, src)
	msg := ""
	if err != nil {
		var p *Problem
		if !errors.As(err, &p) {
			return err
		}
		msg = clip(p.Message, 300)
	}
	if e := s.Q.MarkSensorSource(ctx, dbgen.MarkSensorSourceParams{ID: src.ID, At: stamp(s.Now()), Error: text(msg)}); e != nil {
		return e
	}
	return err
}

func (s *Service) syncHA(ctx context.Context, src dbgen.SensorSource) error {
	token, err := s.Vault.Open(src.CredentialCiphertext, s.haPurpose(src.WorkspaceID))
	if err != nil || token == "" {
		return invalid("token", "The saved Home Assistant token cannot be opened. Paste it again.")
	}
	home := haHome{src.BaseUrl, token, src.TlsFingerprint.String}
	rows, err := s.Q.SoilSensors(ctx, src.WorkspaceID)
	if err != nil {
		return err
	}
	now := s.Now()
	sensors := map[string]dbgen.SoilSensorsRow{}
	behind := []string{}
	from := now
	for _, r := range rows {
		if r.SourceID != src.ID {
			continue
		}
		sensors[r.ExternalID] = r
		since := now.AddDate(0, 0, -7)
		if r.LastAt.Valid && r.LastAt.Time.After(since) {
			since = r.LastAt.Time
		}
		if now.Sub(since) > 20*time.Minute {
			behind = append(behind, r.ExternalID)
			if since.Before(from) {
				from = since
			}
		}
	}
	if len(sensors) == 0 {
		return nil
	}
	if len(behind) > 0 {
		q := url.Values{"filter_entity_id": {strings.Join(behind, ",")}, "end_time": {now.UTC().Format(time.RFC3339)}}
		var history [][]haState
		// History needs the recorder integration. Live readings work without it.
		if err := s.HA.get(ctx, home, "/api/history/period/"+url.PathEscape(from.UTC().Format(time.RFC3339))+"?"+q.Encode()+"&minimal_response&no_attributes", 32<<20, &history); err == nil {
			for _, list := range history {
				if len(list) == 0 {
					continue
				}
				r, ok := sensors[list[0].EntityID] // minimal responses name only the first row
				if !ok {
					continue
				}
				lastBucket := time.Time{}
				for _, h := range list {
					at, ok := haTime(h.LastUpdated, h.LastChanged)
					v := percent(h.State)
					if !ok || v == nil || at.After(now) || !at.After(from.Add(-time.Second)) || at.Sub(lastBucket) < 5*time.Minute {
						continue
					}
					lastBucket = at
					if err := s.Q.AddSoilReading(ctx, dbgen.AddSoilReadingParams{SensorID: r.ID, ObservedAt: stamp(at), MoisturePct: *numeric(v, 2)}); err != nil {
						return err
					}
				}
			}
		}
	}
	var states []haState
	if err := s.HA.get(ctx, home, "/api/states", 32<<20, &states); err != nil {
		return err
	}
	cells := batteries(states)
	for entity, r := range sensors {
		if b, ok := cells[stem(entity)]; ok {
			if err := s.Q.SetSensorBattery(ctx, b.params(r.ID)); err != nil {
				return err
			}
		}
	}
	for _, st := range states {
		r, ok := sensors[st.EntityID]
		v := percent(st.State)
		if !ok || v == nil {
			continue // unavailable or unknown is never stored as a value
		}
		at, reported := haTime(st.LastReported)
		if !reported {
			// Older releases omit last_reported and leave last_updated behind
			// while a steady value repeats. The entity is available, so the
			// value is current as of this poll.
			at = now
		}
		if at.After(now) {
			at = now
		}
		if err := s.Q.AddSoilReading(ctx, dbgen.AddSoilReadingParams{SensorID: r.ID, ObservedAt: stamp(at), MoisturePct: *numeric(v, 2)}); err != nil {
			return err
		}
	}
	return nil
}
