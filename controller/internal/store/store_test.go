package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"miniclimate/internal/home"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"), func(m string) { t.Log(m) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func sample() *home.Data {
	return &home.Data{
		Seq:     9,
		Enabled: true,
		Options: home.Options{Eco: true, Coordinate: true},
		Boards:  []home.Board{{ID: "b0b1c2d3e4f5", Name: "Bed"}, {ID: "a0b1c2d3e4f5", Name: "Hall"}},
		Rooms: []home.Room{
			{ID: 5, Name: "Living", Enabled: true, TargetC: 23.5, SensorBoard: home.Ptr("a0b1c2d3e4f5")},
			{ID: 2, Name: "Spare", ManualLocked: true, TargetC: 18},
		},
		Devices: []home.Device{
			{ID: 7, Name: "AC", Enabled: true, RoomID: 5, Type: "ac", ThermalEffect: home.EffectCools,
				IRBoard: home.Ptr("a0b1c2d3e4f5"), Generation: 3, Commands: []home.Command{
					{Label: "on", Frame: 8, Role: home.RolePowerOn, Symbols: 34},
					{Label: "fast", Frame: 9, Role: home.RoleSpeed, Level: 3, Symbols: 40}}},
			{ID: 6, Name: "Fan", RoomID: 2, ThermalEffect: home.EffectNone, Commands: []home.Command{}},
		},
	}
}

func TestMigrationsAreIdempotentAndVersioned(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	for i := 0; i < 2; i++ {
		s, err := Open(path, func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		var v int
		s.db.QueryRow("PRAGMA user_version").Scan(&v)
		if v != SchemaVersion {
			t.Fatalf("version %d", v)
		}
		if i == 1 {
			s.db.Exec("PRAGMA user_version = 99")
		}
		s.Close()
	}
	if _, err := Open(path, func(string) {}); err == nil {
		t.Fatal("a newer schema must be refused, not overwritten")
	}
}

func TestConfigRoundTrip(t *testing.T) {
	s := open(t)
	if s.HasConfig() {
		t.Fatal("new database has config")
	}
	empty, err := s.LoadConfig()
	if err != nil || empty.Rooms == nil || empty.Devices == nil || empty.Boards == nil {
		t.Fatalf("empty config must use empty lists: %+v %v", empty, err)
	}
	want := sample()
	if err := s.SaveConfig(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}
	// Saving again replaces, never appends.
	want.Devices = want.Devices[:1]
	want.Rooms = want.Rooms[:1]
	s.SaveConfig(want)
	got, _ = s.LoadConfig()
	if !reflect.DeepEqual(got, want) || !s.HasConfig() {
		t.Fatalf("replace: %+v", got)
	}
}

func TestFrames(t *testing.T) {
	s := open(t)
	raw := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	if err := s.Save(3, raw); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(3); err != nil || string(got) != string(raw) {
		t.Fatalf("load %v %v", got, err)
	}
	s.db.Exec("UPDATE ir_frames SET raw = ? WHERE number = 3", []byte{9, 9})
	if _, err := s.Load(3); !errors.Is(err, ErrDamaged) {
		t.Fatalf("corruption: %v", err)
	}
	s.Discard(3)
	if _, err := s.Load(3); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discarded: %v", err)
	}
}

func TestLearning(t *testing.T) {
	s := open(t)
	rows := map[string][]float64{"7/cools/3": {4, 5.5, .2, 900, 1200, 2}}
	if err := s.SaveLearning(rows); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadLearning()
	if err != nil || !reflect.DeepEqual(got, rows) {
		t.Fatalf("learning %v %v", got, err)
	}
	s.SaveLearning(map[string][]float64{})
	if got, _ := s.LoadLearning(); len(got) != 0 {
		t.Fatal("learning not replaced")
	}
}

func TestHistory(t *testing.T) {
	s := open(t)
	t0 := time.UnixMilli(1_700_000_000_000)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) { // writers from many goroutines, like the MQTT handler and room workers
			defer wg.Done()
			at := t0.Add(time.Duration(i) * time.Second)
			s.Telemetry(at, "a0b1c2d3e4f5", map[string]any{"ok": true, "t": 20 + float64(i)/10, "rh": 50.0, "up": i})
			s.RoomSample(RoomSample{At: at, RoomID: 1, Valid: true, TempC: home.Ptr(21.0), TargetC: 22,
				EffectiveTargetC: home.Ptr(21.5), RoomEnabled: true})
			s.DeviceSample(DeviceSample{At: at, DeviceID: 2, RoomID: 1, ThermalEffect: "cools", AssumedOn: i%2 == 0,
				Verification: "WORKING", DeltaC: home.Ptr(-.3)})
		}(i)
	}
	wg.Wait()
	s.Transmission(Transmission{At: t0, DeviceID: 2, RoomID: 1, BoardID: home.Ptr("a0b1c2d3e4f5"), Label: "on",
		Role: "power_on", Source: "manual", OK: false, Error: "Board error: tx_failed", Latency: 120 * time.Millisecond})
	s.BoardStatus(t0, "a0b1c2d3e4f5", false)
	s.Event(t0, "AC · on")
	s.Flush()

	tel, err := s.History(SeriesTelemetry, "a0b1c2d3e4f5", t0.Add(10*time.Second), t0.Add(20*time.Second), 100)
	if err != nil || len(tel) != 10 {
		t.Fatalf("telemetry window: %d %v", len(tel), err)
	}
	if tel[0]["ts_ms"].(int64) != t0.Add(10*time.Second).UnixMilli() || tel[0]["temp_c"] != 21.0 ||
		len(tel[0]["raw"].(json.RawMessage)) == 0 {
		t.Fatalf("row %v", tel[0])
	}
	if rows, _ := s.History(SeriesTelemetry, "ffffffffffff", t0, t0.Add(time.Hour), 100); len(rows) != 0 {
		t.Fatal("key filter")
	}
	if rows, _ := s.History(SeriesDeviceSamples, 2, t0, t0.Add(time.Hour), 5); len(rows) != 5 || rows[0]["delta_c"] != -.3 {
		t.Fatalf("limit / values: %v", rows)
	}
	tx, _ := s.History(SeriesTransmissions, nil, t0, t0.Add(time.Hour), 10)
	if len(tx) != 1 || tx[0]["latency_ms"] != int64(120) || tx[0]["source"] != "manual" || tx[0]["ok"] != int64(0) {
		t.Fatalf("transmission %v", tx)
	}
	st, _ := s.Stats()
	if r := st["rows"].(map[string]int64); r["telemetry"] != 50 || r["events"] != 1 || r["board_status"] != 1 {
		t.Fatalf("stats %v", st)
	}

	// Prune only touches history.
	s.SaveConfig(sample())
	s.now = func() time.Time { return t0.Add(25 * time.Second) }
	n, err := s.Prune(0)
	if err != nil || n != 25*3+3 {
		t.Fatalf("pruned %d %v", n, err)
	}
	if cfg, _ := s.LoadConfig(); len(cfg.Devices) != 2 {
		t.Fatal("prune removed configuration")
	}
}

func TestSnapshotAndClose(t *testing.T) {
	s := open(t)
	s.SaveConfig(sample())
	s.Event(time.Now(), "queued before the snapshot")
	s.Flush()
	snap := filepath.Join(t.TempDir(), "snap.db")
	if err := s.Snapshot(snap); err != nil {
		t.Fatal(err)
	}
	c, err := Open(snap, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if cfg, _ := c.LoadConfig(); len(cfg.Rooms) != 2 {
		t.Fatal("snapshot config")
	}
	if st, _ := c.Stats(); st["rows"].(map[string]int64)["events"] != 1 {
		t.Fatal("snapshot history")
	}

	// Close flushes what is still queued; later records are ignored safely.
	path := filepath.Join(t.TempDir(), "c.db")
	s2, _ := Open(path, func(string) {})
	s2.Event(time.Now(), "last words")
	s2.Close()
	s2.Event(time.Now(), "after close")
	s2.Flush()
	s3, _ := Open(path, func(string) {})
	defer s3.Close()
	if st, _ := s3.Stats(); st["rows"].(map[string]int64)["events"] != 1 {
		t.Fatalf("close did not flush: %v", st)
	}
}

func TestImport(t *testing.T) {
	s := open(t)
	py := []byte(`{"rooms": [{"id": 1, "name": "Den", "enabled": true, "target_c": 24.5, "manual_locked": false,
		"sensor_board": null}], "devices": [], "enabled": false, "seq": 3, "boards": [], "eco": true}`)
	err := s.Import(Legacy{Settings: py, Learning: map[string][]float64{"2/cools/0": {1, 2, .1, 3, 4, 5}},
		Frames: map[int][]byte{3: {1, 2, 3, 4}}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.LoadConfig()
	if len(cfg.Rooms) != 1 || cfg.Seq != 3 || !cfg.Eco {
		t.Fatalf("imported %+v", cfg)
	}
	if raw, err := s.Load(3); err != nil || len(raw) != 4 {
		t.Fatal("frame not imported")
	}
	if l, _ := s.LoadLearning(); len(l) != 1 {
		t.Fatal("learning not imported")
	}
	if err := s.Import(Legacy{Settings: py}); err == nil {
		t.Fatal("import over existing configuration")
	}
}
