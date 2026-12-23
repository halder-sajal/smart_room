package control

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"miniclimate/internal/home"
)

// The golden runs are recorded from the Python reference by
// tools/oracle/gen_golden.py: 40 randomized 33-hour runs with realistic
// appliance physics (weak, dead, reversed and stubborn units), sensor
// dropouts, timing gaps, IR failures, manual commands and setting changes.
// The Go controller must reproduce every IR send, log line and status.

type goldenRun struct {
	Seed        int             `json:"seed"`
	Data        json.RawMessage `json:"data"`
	Steps       []goldenStep    `json:"steps"`
	FailIndices []int           `json:"fail_indices"`
}

type goldenEvent struct {
	Op     string          `json:"op"`
	Value  json.RawMessage `json:"value"`
	ID     int             `json:"id"`
	Field  string          `json:"field"`
	Key    string          `json:"key"`
	Device int             `json:"device"`
	Label  string          `json:"label"`
	Temp   *float64        `json:"temp"`
	On     bool            `json:"on"`
	Error  string          `json:"error"`
	TX     [][]any         `json:"tx"`
	Fail   []int           `json:"fail"`
	Clock  float64         `json:"clock"`
}

type goldenStep struct {
	DT      float64       `json:"dt"`
	Now     float64       `json:"now"`
	Events  []goldenEvent `json:"events"`
	Reading struct {
		Valid       bool     `json:"valid"`
		TempC       *float64 `json:"temp_c"`
		HumidityPct *float64 `json:"humidity_pct"`
	} `json:"reading"`
	Fail  []int    `json:"fail"`
	TX    [][]any  `json:"tx"`
	Log   []string `json:"log"`
	Clock float64  `json:"clock"`
	Brief [][]any  `json:"brief"`
	Full  *struct {
		Views     []any              `json:"views"`
		History   []float64          `json:"history"`
		Candidate *float64           `json:"candidate"`
		Targets   map[string]float64 `json:"targets"`
	} `json:"full"`
}

type fakeClock struct{ t float64 }

func (c *fakeClock) Now() float64    { return c.t }
func (c *fakeClock) Sleep(s float64) { c.t += s }

type scriptedTX struct {
	clock *fakeClock
	fail  map[int]bool
	count int
	sent  [][]any
	fails []int
}

func (s *scriptedTX) Ready(*home.Device) error { return nil }
func (s *scriptedTX) Transmit(cmd *home.Command, d *home.Device) error {
	i := s.count
	s.count++
	if s.fail[i] {
		s.fails = append(s.fails, i)
		return errors.New("simulated IR failure")
	}
	s.sent = append(s.sent, []any{s.clock.t, float64(d.ID), cmd.Label})
	return nil
}

func (s *scriptedTX) take() ([][]any, []int) {
	sent, fails := s.sent, s.fails
	s.sent, s.fails = nil, nil
	return sent, fails
}

// normalize turns a Go value into the generic JSON shape Python produced.
func normalize(t *testing.T, v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func empty(v any) bool {
	l, ok := v.([]any)
	return v == nil || (ok && len(l) == 0)
}

func diff(path string, want, got any) string {
	// An empty Python list and a nil Go slice are the same thing here.
	if _, isList := want.([]any); (isList || want == nil) && empty(want) && empty(got) {
		return ""
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: want object, got %v", path, got)
		}
		for k := range w {
			if _, ok := g[k]; !ok {
				return fmt.Sprintf("%s.%s: missing", path, k)
			}
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				return fmt.Sprintf("%s.%s: unexpected", path, k)
			}
			if d := diff(path+"."+k, w[k], g[k]); d != "" {
				return d
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return fmt.Sprintf("%s: want %v, got %v", path, want, got)
		}
		for i := range w {
			if d := diff(fmt.Sprintf("%s[%d]", path, i), w[i], g[i]); d != "" {
				return d
			}
		}
	case float64:
		g, ok := got.(float64)
		// Python prints exact doubles; the arithmetic is identical, so demand equality.
		if !ok || (g != w && !(math.IsNaN(g) && math.IsNaN(w))) {
			return fmt.Sprintf("%s: want %v, got %v", path, want, got)
		}
	default:
		if !reflect.DeepEqual(want, got) {
			return fmt.Sprintf("%s: want %#v, got %#v", path, want, got)
		}
	}
	return ""
}

func check(t *testing.T, where string, want, got any) {
	t.Helper()
	if d := diff(where, normalize(t, want), normalize(t, got)); d != "" {
		t.Fatal(d)
	}
}

func applyEvent(t *testing.T, data *home.Data, c *Controller, tx *scriptedTX, clock *fakeClock, e goldenEvent, where string) {
	switch e.Op {
	case "enabled":
		json.Unmarshal(e.Value, &data.Enabled)
	case "option":
		var v bool
		json.Unmarshal(e.Value, &v)
		switch e.Key {
		case "adaptive":
			data.Adaptive = v
		case "comfort":
			data.Comfort = v
		case "coordinate":
			data.Coordinate = v
		case "eco":
			data.Eco = v
		}
	case "room":
		r := data.Room(e.ID)
		if e.Field == "enabled" {
			json.Unmarshal(e.Value, &r.Enabled)
		} else {
			json.Unmarshal(e.Value, &r.TargetC)
		}
	case "device":
		d := data.Device(e.ID)
		if e.Field == "enabled" {
			json.Unmarshal(e.Value, &d.Enabled)
		} else {
			json.Unmarshal(e.Value, &d.ThermalEffect)
		}
	case "manual":
		d := data.Device(e.Device)
		var cmd *home.Command
		for i := range d.Commands {
			if d.Commands[i].Label == e.Label {
				cmd = &d.Commands[i]
			}
		}
		tx.take()
		errText := ""
		if err := c.Manual(d, data.Room(d.RoomID), cmd, e.Temp, data.Enabled); err != nil {
			errText = err.Error()
		}
		sent, fails := tx.take()
		check(t, where+" manual error", e.Error, errText)
		check(t, where+" manual tx", e.TX, sent)
		check(t, where+" manual fail", e.Fail, fails)
		check(t, where+" manual clock", e.Clock, clock.t)
	case "power":
		c.State(data.Device(e.Device)).Power(e.On, e.Temp, clock.t)
	default:
		t.Fatalf("%s: unknown event %q", where, e.Op)
	}
}

func replay(t *testing.T, path string) {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var run goldenRun
	if err := json.NewDecoder(gz).Decode(&run); err != nil {
		t.Fatal(err)
	}
	var data home.Data
	if err := json.Unmarshal(run.Data, &data); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: 1000}
	tx := &scriptedTX{clock: clock, fail: map[int]bool{}}
	for _, i := range run.FailIndices {
		tx.fail[i] = true
	}
	var logs []string
	c := New(clock, tx, func(m string) { logs = append(logs, m) })
	for n, step := range run.Steps {
		where := fmt.Sprintf("step %d", n)
		clock.t += step.DT
		for _, e := range step.Events {
			applyEvent(t, &data, c, tx, clock, e, where)
		}
		check(t, where+" now", step.Now, clock.t)
		logs = nil
		tx.take()
		reading := home.Reading{Valid: step.Reading.Valid, TempC: step.Reading.TempC, HumidityPct: step.Reading.HumidityPct}
		c.Sample(&data, reading, clock.t)
		sent, fails := tx.take()
		check(t, where+" tx", step.TX, sent)
		check(t, where+" fail", step.Fail, fails)
		check(t, where+" log", step.Log, logs)
		check(t, where+" clock", step.Clock, clock.t)
		brief := make([][]any, 0, len(data.Devices))
		for i := range data.Devices {
			s := c.State(&data.Devices[i])
			brief = append(brief, []any{data.Devices[i].ID, s.On, s.Known, s.Status, s.Speed, s.Reason, s.Fault, s.Cycles})
		}
		check(t, where+" brief", step.Brief, brief)
		if step.Full != nil {
			views := make([]View, 0, len(data.Devices))
			for i := range data.Devices {
				views = append(views, c.State(&data.Devices[i]).View(&data.Devices[i], clock.t))
			}
			check(t, where+" views", step.Full.Views, views)
			check(t, where+" history", step.Full.History, c.History)
			check(t, where+" candidate", step.Full.Candidate, c.Candidate)
			check(t, where+" targets", step.Full.Targets, c.Targets)
		}
	}
}

func TestGoldenRuns(t *testing.T) {
	paths, _ := filepath.Glob("../../testdata/golden/*.json.gz")
	if len(paths) == 0 {
		t.Fatal("no golden runs; generate them with tools/oracle/gen_golden.py")
	}
	for _, p := range paths {
		t.Run(filepath.Base(p), func(t *testing.T) {
			t.Parallel()
			replay(t, p)
		})
	}
}
