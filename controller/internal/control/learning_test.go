package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miniclimate/internal/home"
)

func learningFixture(t *testing.T) (string, *home.Data, *Controller, StateOf, *[]string) {
	dir := t.TempDir()
	data := &home.Data{Devices: []home.Device{
		{ID: 2, RoomID: 1, Name: "AC", ThermalEffect: home.EffectCools, Enabled: true},
		{ID: 3, RoomID: 1, Name: "Heater", ThermalEffect: home.EffectHeats, Enabled: true},
	}}
	var logs []string
	c := New(&fakeClock{}, readyErr{}, func(m string) { logs = append(logs, m) })
	stateOf := func(d *home.Device, f func(*State)) { f(c.State(d)) }
	return filepath.Join(dir, "learning.json"), data, c, stateOf, &logs
}

func TestLearningRoundTrip(t *testing.T) {
	path, data, c, stateOf, logs := learningFixture(t)
	st := LoadLearning(LearningFile{path}, data, stateOf, func(m string) { *logs = append(*logs, m) })
	expect(t, len(*logs) == 0, "no file is not an error: %v", *logs)
	s := c.State(&data.Devices[0])
	s.Learned = Learned{Cycles: 3, Rate: 5.5, Coast: .2, RunS: 900, RestS: 1200, Rebound: 2}
	st.Update(data, stateOf, 100, false)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved learningFile
	json.Unmarshal(b, &saved)
	expect(t, saved.Version == 1 && len(saved.Rows) == 1, "saved: %s", b)
	if _, ok := saved.Rows["2/cools/0"]; !ok {
		t.Fatalf("identity key missing: %s", b)
	}

	// A new controller reloads only into the matching identity.
	_, _, c2, _, _ := learningFixture(t)
	stateOf2 := func(d *home.Device, f func(*State)) { f(c2.State(d)) }
	LoadLearning(LearningFile{path}, data, stateOf2, func(string) {})
	expect(t, c2.State(&data.Devices[0]).Learned == s.Learned, "reloaded %+v", c2.State(&data.Devices[0]).Learned)
	expect(t, c2.State(&data.Devices[1]).Cycles == 0, "heater untouched")

	// A reset bumps the generation, so the old row no longer matches.
	data.Devices[0].Generation = 1
	_, _, c3, _, _ := learningFixture(t)
	LoadLearning(LearningFile{path}, data, func(d *home.Device, f func(*State)) { f(c3.State(d)) }, func(string) {})
	expect(t, c3.State(&data.Devices[0]).Cycles == 0, "generation change ignores old row")
}

func TestLearningWriteInterval(t *testing.T) {
	path, data, c, stateOf, _ := learningFixture(t)
	st := LoadLearning(LearningFile{path}, data, stateOf, func(string) {})
	s := c.State(&data.Devices[0])
	s.Cycles = 1
	st.Update(data, stateOf, 100, false)
	s.Cycles = 2
	st.Update(data, stateOf, 200, false) // within 30 min: skipped
	b, _ := os.ReadFile(path)
	expect(t, json.Valid(b) && contains(string(b), "[1,"), "first write kept: %s", b)
	st.Update(data, stateOf, 200+writeInterval, false)
	b, _ = os.ReadFile(path)
	expect(t, contains(string(b), "[2,"), "second write after interval: %s", b)
	s.Cycles = 3
	st.Update(data, stateOf, 300+writeInterval, true) // forced
	b, _ = os.ReadFile(path)
	expect(t, contains(string(b), "[3,"), "forced write: %s", b)
}

func TestLearningSkipsProvisionalCooling(t *testing.T) {
	path, data, c, stateOf, _ := learningFixture(t)
	st := LoadLearning(LearningFile{path}, data, stateOf, func(string) {})
	s := c.State(&data.Devices[0])
	s.Cycles = 1
	st.Update(data, stateOf, 0, true)
	s.Cycles = 2
	s.Check = true // OFF verification still running
	st.Update(data, stateOf, 0, true)
	b, _ := os.ReadFile(path)
	expect(t, contains(string(b), "[1,"), "provisional cycle not committed: %s", b)
}

func TestLearningRejectsBadRows(t *testing.T) {
	path, data, c, stateOf, logs := learningFixture(t)
	os.WriteFile(path, []byte(`{"version":1,"rows":{
		"2/cools/0":[2.5,5,0.2,900,1200,2],
		"3/heats/0":[2,99,0.2,900,1200,2]}}`), 0o644)
	LoadLearning(LearningFile{path}, data, stateOf, func(m string) { *logs = append(*logs, m) })
	expect(t, c.State(&data.Devices[0]).Cycles == 0, "fractional cycles rejected")
	expect(t, c.State(&data.Devices[1]).Cycles == 0, "rate above limit rejected")
	expect(t, len(*logs) == 0, "bad rows are skipped silently")

	for _, bad := range []string{`{"version":2,"rows":{}}`, `not json`, `{"version":1}`} {
		os.WriteFile(path, []byte(bad), 0o644)
		*logs = nil
		LoadLearning(LearningFile{path}, data, stateOf, func(m string) { *logs = append(*logs, m) })
		expect(t, len(*logs) == 1 && (*logs)[0] == "Learning unavailable · using defaults", "bad file %q: %v", bad, *logs)
	}
}

func TestLearningWriteFailureIsLogged(t *testing.T) {
	_, data, c, stateOf, _ := learningFixture(t)
	var logs []string
	st := LoadLearning(LearningFile{filepath.Join(t.TempDir(), "missing-dir", "learning.json")}, data, stateOf,
		func(m string) { logs = append(logs, m) })
	c.State(&data.Devices[0]).Cycles = 1
	st.Update(data, stateOf, 0, false)
	expect(t, len(logs) == 1 && logs[0] == "Could not save learning · retry in 30 min", "logs %v", logs)
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
