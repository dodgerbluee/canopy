package garden

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func entity(id, class, unit, value string) haState {
	s := haState{EntityID: id, State: value}
	s.Attributes.DeviceClass, s.Attributes.Unit = class, unit
	return s
}

func TestBatteryFollowsItsOwnProbe(t *testing.T) {
	got := batteries([]haState{
		entity("sensor.gw2000a_soil_battery_1", "voltage", "V", "1.1"),
		entity("sensor.gw2000a_battery_1", "battery", "%", "5"), // a thermometer on channel 1
		entity("sensor.gw2000a_soil_moisture_1", "moisture", "%", "40"),
		entity("sensor.fig_battery", "battery", "%", "9"),
		entity("binary_sensor.lemon_battery", "battery", "", "on"),
		entity("sensor.fern_battery", "battery", "%", "unavailable"),
	})
	one := got[stem("sensor.gw2000a_soil_moisture_1")]
	if one.volts == nil || *one.volts != 1.1 || one.pct != nil {
		t.Fatalf("%+v", one)
	}
	if fig := got[stem("sensor.fig_soil_moisture")]; fig.pct != nil {
		t.Fatal("matched a battery that never says soil")
	}
	if fig := got[stem("sensor.fig_moisture")]; fig.pct == nil || *fig.pct != 9 {
		t.Fatalf("%+v", fig)
	}
	if lemon := got[stem("sensor.lemon_moisture")]; lemon.low == nil || !*lemon.low {
		t.Fatalf("%+v", lemon)
	}
	if _, ok := got["fern"]; ok {
		t.Fatal("unavailable became a value")
	}
	pct := 9
	for _, s := range []Sensor{{BatteryVolts: f(1.1)}, {BatteryPct: &pct}, {BatteryLow: true}} {
		s.ID, s.Name = "s", "Pot"
		if g := find(Analyze(base(nil, nil, s)), "SENSOR_BATTERY"); g == nil {
			t.Errorf("no warning for %+v", s)
		}
	}
	full := 90
	if g := find(Analyze(base(nil, nil, Sensor{ID: "s", BatteryPct: &full, BatteryVolts: f(1.5)})), "SENSOR_BATTERY"); g != nil {
		t.Fatal(g)
	}
}

func TestSelfSignedHomeAssistantIsExplainedAndPinned(t *testing.T) {
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	sum := sha256.Sum256(srv.Certificate().Raw)
	pinned := hex.EncodeToString(sum[:])
	c := &haClient{}
	_, err := c.moisture(context.Background(), haHome{base: srv.URL, token: "t"})
	if err == nil || !strings.Contains(err.Error(), showFingerprint(pinned)) || calls != 0 {
		t.Fatalf("no fingerprint offered: %v (%d requests carried the token)", err, calls)
	}
	if _, err = c.moisture(context.Background(), haHome{srv.URL, "t", pinned}); err != nil {
		t.Fatal(err)
	}
	_, err = c.moisture(context.Background(), haHome{srv.URL, "t", strings.Repeat("ab", 32)})
	if err == nil || !strings.Contains(err.Error(), "different certificate") || calls != 1 {
		t.Fatalf("wrong certificate accepted: %v, %d", err, calls)
	}
	if v, err := normalizeFingerprint(showFingerprint(pinned)); err != nil || v != pinned {
		t.Fatal(v, err)
	}
	if _, err := normalizeFingerprint("abcd"); err == nil {
		t.Fatal("short fingerprint accepted")
	}
	for in, want := range map[string]string{"192.168.1.20:8123/": "http://192.168.1.20:8123", "https://ha.home": "https://ha.home"} {
		if got, err := normalizeHA(in); err != nil || got != want {
			t.Error(in, got, err)
		}
	}
	if _, err := normalizeHA("https://home.example/hass"); err == nil || !strings.Contains(err.Error(), "/hass") {
		t.Fatal("a sub-path needs its own message", err)
	}
}

func TestOnlySoilIsTickedForTheOwner(t *testing.T) {
	for name, want := range map[string]bool{
		"Lemon pot": true, "Tomato bed WH51": true, "Fern by the stairs": true, "Fairy garden": true,
		"Basement leak soil probe": true, "Kitchen basil": true,
		"Basement": false, "Water Leak Sensor": false, "Fridge moisture": false, "Outdoor air": false, "Washing machine": false, "Bathroom": false,
	} {
		if got := likelySoil("sensor.x", name); got != want {
			t.Errorf("%q: %v", name, got)
		}
	}
	if likelySoil("sensor.basement_moisture", "Moisture") || !likelySoil("sensor.gw2000_soil_moisture_1", "Air plant") {
		t.Error("the entity id counts too")
	}
}
