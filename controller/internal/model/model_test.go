package model

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"miniclimate/internal/bridge"
	"miniclimate/internal/control"
	"miniclimate/internal/home"
	"miniclimate/internal/ir"
)

type clock struct {
	mu sync.Mutex
	t  float64
}

func (c *clock) Now() float64 { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Sleep(s float64) {
	c.mu.Lock()
	c.t += s
	c.mu.Unlock()
}

type request struct {
	board, command string
	payload        map[string]any
}

type fakeBoards struct {
	mu       sync.Mutex
	online   map[string]bool
	readings map[string]home.Reading
	requests []request
	forgot   []string
	reply    func(r request) (map[string]any, error)
}

func newFakeBoards(ids ...string) *fakeBoards {
	f := &fakeBoards{online: map[string]bool{}, readings: map[string]home.Reading{}}
	for _, id := range ids {
		f.online[id] = true
	}
	return f
}

func (f *fakeBoards) Online(id string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.online[id] }
func (f *fakeBoards) Known(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.online[id]
	return ok
}
func (f *fakeBoards) Reading(id string) home.Reading {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readings[id]
}
func (f *fakeBoards) Snapshot() map[string]bridge.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bridge.Status{}
	for id, on := range f.online {
		out[id] = bridge.Status{Online: on, Info: bridge.Info{"fw": "0.1.0"}}
	}
	return out
}
func (f *fakeBoards) Request(ctx context.Context, id, command string, payload map[string]any, _ time.Duration) (map[string]any, error) {
	r := request{id, command, payload}
	f.mu.Lock()
	f.requests = append(f.requests, r)
	reply := f.reply
	f.mu.Unlock()
	if reply != nil {
		return reply(r)
	}
	return map[string]any{"ok": true}, nil
}
func (f *fakeBoards) Forget(id string) { f.mu.Lock(); f.forgot = append(f.forgot, id); f.mu.Unlock() }

func (f *fakeBoards) setTemp(id string, t float64) {
	f.mu.Lock()
	f.readings[id] = home.Reading{Valid: true, TempC: home.Ptr(t), HumidityPct: home.Ptr(50.0), AgeS: home.Ptr(1)}
	f.mu.Unlock()
}

func (f *fakeBoards) sent(command string) []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []request
	for _, r := range f.requests {
		if r.command == command {
			out = append(out, r)
		}
	}
	return out
}

const (
	B1 = "a0b1c2d3e4f5"
	B2 = "b0b1c2d3e4f5"
)

func validFrame() string {
	b := make([]byte, 0, 40)
	for _, w := range []uint32{9000 | 1<<15 | 4500<<16, 560 | 1<<15 | 1690<<16, 560 | 1<<15 | 560<<16, 560 | 1<<15} {
		b = binary.LittleEndian.AppendUint32(b, w)
	}
	return ir.Encode(b)
}

func open(t *testing.T, dir string, fb *fakeBoards) (*Model, *clock) {
	t.Helper()
	c := &clock{t: 1000}
	m, err := Open(dir, fb, c)
	if err != nil {
		t.Fatal(err)
	}
	return m, c
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func userError(t *testing.T, err error, msg string) {
	t.Helper()
	var ue *UserError
	if !errors.As(err, &ue) || ue.Msg != msg {
		t.Fatalf("want %q, got %v", msg, err)
	}
}

// setup: two adopted boards, a room sensed by B1 and an AC learned on B1.
func setup(t *testing.T) (*Model, *fakeBoards, *clock, RoomView, home.Device) {
	fb := newFakeBoards(B1, B2)
	fb.reply = func(r request) (map[string]any, error) {
		if r.command == "learn" {
			return map[string]any{"ok": true, "symbols": validFrame()}, nil
		}
		return map[string]any{"ok": true}, nil
	}
	m, c := open(t, t.TempDir(), fb)
	must[home.Board](t)(m.AdoptBoard(B1, "Living"))
	must[home.Board](t)(m.AdoptBoard(B2, "Bedroom"))
	room := must[RoomView](t)(m.CreateRoom("Living", home.Ptr(B1)))
	ac := must[home.Device](t)(m.CreateDevice(room.ID, "AC", "ac", nil))
	for _, label := range []string{"on", "off"} {
		must[home.Device](t)(m.Learn(context.Background(), ac.ID, label))
	}
	must[home.Device](t)(m.SetCommandRole(ac.ID, "on", home.RolePowerOn, 0))
	ac = must[home.Device](t)(m.SetCommandRole(ac.ID, "off", home.RolePowerOff, 0))
	ac = must[home.Device](t)(m.SetThermalEffect(ac.ID, home.EffectCools))
	return m, fb, c, room, ac
}

func TestStartsDisarmedAndPersists(t *testing.T) {
	m, fb, _, room, ac := setup(t)
	if *ac.IRBoard != B1 || len(ac.Commands) != 2 || ac.Commands[0].Symbols != 4 || ac.Generation != 1 {
		t.Fatalf("device %+v", ac)
	}
	if err := m.SetControlEnabled(true); err != nil {
		t.Fatal(err)
	}
	m2, _ := open(t, m.dir, fb)
	if m2.ControlEnabled() {
		t.Fatal("auto control armed after restart")
	}
	r := must[RoomView](t)(m2.Room(room.ID))
	if r.Name != "Living" || r.TargetC != 22 || *r.SensorBoard != B1 {
		t.Fatalf("room %+v", r)
	}
	if d := must[home.Device](t)(m2.Device(ac.ID)); len(d.Commands) != 2 || d.ThermalEffect != home.EffectCools {
		t.Fatalf("device %+v", d)
	}
}

func TestReadsPythonSettings(t *testing.T) {
	dir := t.TempDir()
	py := `{"rooms": [{"id": 1, "name": "Den", "enabled": true, "target_c": 24.5, "manual_locked": false,
	"sensor_board": "a0b1c2d3e4f5"}], "devices": [{"id": 2, "name": "Fan", "enabled": true, "room_id": 1,
	"type": "fan", "commands": [{"label": "p", "frame": 3, "role": "power", "level": 0, "symbols": 40}],
	"thermal_effect": "circulates", "ir_board": null, "generation": 2}], "enabled": true, "seq": 3,
	"boards": [{"id": "a0b1c2d3e4f5", "name": "Den"}], "eco": true}`
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(py), 0o644)
	m, _ := open(t, dir, newFakeBoards())
	d := must[home.Device](t)(m.Device(2))
	if d.Generation != 2 || d.IRBoard != nil || d.Commands[0].Role != home.RolePower || m.ControlEnabled() {
		t.Fatalf("device %+v", d)
	}
	if st := m.Status(); !st.Options.Eco || st.Enabled {
		t.Fatalf("status %+v", st.Options)
	}
	room := must[RoomView](t)(m.CreateRoom("Next", nil))
	if room.ID != 4 {
		t.Fatalf("seq continues from the file: %d", room.ID)
	}
	if _, err := Open(t.TempDir()+"/missing", newFakeBoards(), &clock{}); err != nil {
		t.Fatalf("missing settings: %v", err)
	}
	bad := t.TempDir()
	os.WriteFile(filepath.Join(bad, "settings.json"), []byte("{"), 0o644)
	if _, err := Open(bad, newFakeBoards(), &clock{}); err == nil {
		t.Fatal("corrupt settings accepted")
	}
}

func TestBoards(t *testing.T) {
	fb := newFakeBoards(B1)
	m, _ := open(t, t.TempDir(), fb)
	_, err := m.AdoptBoard(B2, "x")
	userError(t, err, "Unknown board")
	_, err = m.AdoptBoard(B1, "   ")
	userError(t, err, "Use a name of 1 to 31 bytes")
	_, err = m.AdoptBoard(B1, strings.Repeat("é", 16))
	userError(t, err, "Use a name of 1 to 31 bytes")
	must[home.Board](t)(m.AdoptBoard(B1, "  Hall "))
	_, err = m.AdoptBoard(B1, "Hall")
	userError(t, err, "Board already added")
	if b := must[home.Board](t)(m.RenameBoard(B1, "Lobby")); b.Name != "Lobby" {
		t.Fatal(b)
	}
	room := must[RoomView](t)(m.CreateRoom("R", home.Ptr(B1)))
	list := m.Boards()
	if len(list) != 1 || !list[0].Adopted || *list[0].Name != "Lobby" || list[0].SensorFor[0] != room.ID || !list[0].Online {
		t.Fatalf("boards %+v", list)
	}
	userError(t, m.ForgetBoard(B1), "Board is in use by a room or device")
	must[RoomView](t)(m.SetRoomSensor(room.ID, nil))
	if err := m.ForgetBoard(B1); err != nil {
		t.Fatal(err)
	}
	if len(fb.forgot) != 0 {
		t.Fatal("an online board's retained topics must not be cleared")
	}
	userError(t, m.ForgetBoard(B1), "Board is online")
	fb.online[B1] = false
	if err := m.ForgetBoard(B1); err != nil || len(fb.forgot) != 1 {
		t.Fatalf("forget offline: %v %v", err, fb.forgot)
	}
	userError(t, m.IdentifyBoard(context.Background(), B1), "Board offline")
	fb.online[B1] = true
	if err := m.IdentifyBoard(context.Background(), B1); err != nil || len(fb.sent("identify")) != 1 {
		t.Fatalf("identify: %v", err)
	}
}

func TestRoomsAndDevices(t *testing.T) {
	m, _, _, room, ac := setup(t)
	_, err := m.CreateRoom("Other", home.Ptr(B1))
	userError(t, err, "That board is already the sensor for another room")
	_, err = m.CreateRoom("Other", home.Ptr("c0b1c2d3e4f5"))
	userError(t, err, "Add the board first")
	bed := must[RoomView](t)(m.CreateRoom("Bed", home.Ptr(B2)))
	_, err = m.SetRoomSensor(bed.ID, home.Ptr(B1))
	userError(t, err, "That board is already the sensor for another room")

	r := must[RoomView](t)(m.AdjustTarget(room.ID, 1))
	r = must[RoomView](t)(m.AdjustTarget(room.ID, -.5))
	if r.TargetC != 22.5 {
		t.Fatal(r.TargetC)
	}
	_, err = m.AdjustTarget(room.ID, 2)
	userError(t, err, "Invalid step")
	for i := 0; i < 30; i++ {
		r = must[RoomView](t)(m.AdjustTarget(room.ID, 1))
	}
	if r.TargetC != 32 {
		t.Fatalf("clamped %v", r.TargetC)
	}

	// The device's IR board defaults to the room's sensor board and can be changed.
	fan := must[home.Device](t)(m.CreateDevice(bed.ID, "Fan", "a-very-long-type-name", nil))
	if *fan.IRBoard != B2 || fan.Type != "a-very-long-typ" || fan.ThermalEffect != home.EffectNone {
		t.Fatalf("fan %+v", fan)
	}
	fan = must[home.Device](t)(m.SetIRBoard(fan.ID, home.Ptr(B1)))
	if *fan.IRBoard != B1 {
		t.Fatal("ir board")
	}
	if n := len(m.Devices(&bed.ID)); n != 1 {
		t.Fatalf("devices in bed: %d", n)
	}
	_, err = m.CreateDevice(99, "x", "", nil)
	userError(t, err, "Unknown room")

	userError(t, m.DeleteRoom(room.ID), "Remove the room's devices first")
	frame := filepath.Join(m.dir, fmt.Sprintf("ir%d.bin", ac.Commands[0].Frame))
	if _, err := os.Stat(frame); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteDevice(ac.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(frame); !os.IsNotExist(err) {
		t.Fatal("frames of a deleted device kept")
	}
	if err := m.DeleteRoom(room.ID); err != nil {
		t.Fatal(err)
	}
	_, err = m.Room(room.ID)
	userError(t, err, "Unknown room")
}

func TestCommands(t *testing.T) {
	m, fb, _, room, ac := setup(t)
	_, err := m.SetCommandRole(ac.ID, "off", home.RolePowerOn, 0)
	userError(t, err, "That role is already assigned")
	_, err = m.SetCommandRole(ac.ID, "off", home.RoleSpeed, 4)
	userError(t, err, "Choose speed 1, 2 or 3")
	_, err = m.SetCommandRole(ac.ID, "off", "turbo", 0)
	userError(t, err, "Unknown role")
	_, err = m.SetCommandRole(ac.ID, "nope", home.RoleNone, 0)
	userError(t, err, "Unknown command")
	_, err = m.Learn(context.Background(), ac.ID, "on")
	userError(t, err, "Duplicate label or command limit")
	_, err = m.Learn(context.Background(), ac.ID, "")
	userError(t, err, "Use a label of 1 to 31 bytes")

	if err := m.Fire(ac.ID, "on"); err != nil {
		t.Fatal(err)
	}
	sends := fb.sent("send")
	raw, _ := ir.Decode(sends[0].payload["symbols"].(string))
	if len(sends) != 1 || sends[0].board != B1 || len(raw) != 16 || sends[0].payload["repeat"] != 1 {
		t.Fatalf("send %+v", sends)
	}
	if v := m.Status().Devices[0]; !v.AssumedOn {
		t.Fatalf("estimate after manual on: %+v", v)
	}

	must[RoomView](t)(m.SetManualLock(room.ID, true))
	userError(t, m.Fire(ac.ID, "on"), "Manual controls locked or paused")
	_, err = m.Learn(context.Background(), ac.ID, "x")
	userError(t, err, "Manual controls locked or paused")
	_, err = m.DeleteCommand(ac.ID, "on")
	userError(t, err, "Manual controls locked or paused")
	must[RoomView](t)(m.SetManualLock(room.ID, false))
	d := must[home.Device](t)(m.DeleteCommand(ac.ID, "on"))
	if len(d.Commands) != 1 {
		t.Fatal("delete command")
	}

	if err := m.CorrectState(ac.ID, false); err != nil {
		t.Fatal(err)
	}
	if v := m.Status().Devices[0]; v.AssumedOn {
		t.Fatal("state correction")
	}
}

func TestLearnFailures(t *testing.T) {
	m, fb, _, _, ac := setup(t)
	fb.reply = func(request) (map[string]any, error) { return nil, &bridge.BoardError{Code: "timeout"} }
	_, err := m.Learn(context.Background(), ac.ID, "x")
	userError(t, err, "No remote signal received")
	fb.reply = func(request) (map[string]any, error) { return map[string]any{"ok": true, "symbols": "AAAA"}, nil }
	_, err = m.Learn(context.Background(), ac.ID, "x")
	if err == nil || !strings.HasPrefix(err.Error(), "Captured signal is not usable") {
		t.Fatalf("bad frame: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	fb.reply = func(request) (map[string]any, error) {
		cancel() // the browser gives up while the board is capturing
		return map[string]any{"ok": true, "symbols": validFrame()}, nil
	}
	if _, err = m.Learn(ctx, ac.ID, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if d := must[home.Device](t)(m.Device(ac.ID)); len(d.Commands) != 2 {
		t.Fatal("cancelled capture was stored")
	}
	if m.Events()[0].Message != "Scan cancelled · x discarded" {
		t.Fatalf("events %v", m.Events()[0])
	}
	fb.online[B1] = false
	_, err = m.Learn(context.Background(), ac.ID, "x")
	userError(t, err, "IR board offline")
	d := must[home.Device](t)(m.SetIRBoard(ac.ID, nil))
	_, err = m.Learn(context.Background(), d.ID, "x")
	userError(t, err, "Choose an IR board for this device")
}

func TestAutoControl(t *testing.T) {
	m, fb, c, room, ac := setup(t)
	fb.setTemp(B1, 26)
	m.Sample()
	if len(fb.sent("send")) != 0 {
		t.Fatal("sent while auto control disabled")
	}
	m.SetControlEnabled(true)
	m.Sample()
	if len(fb.sent("send")) != 1 {
		t.Fatalf("auto start: %d sends", len(fb.sent("send")))
	}
	st := m.Status()
	if v := st.Devices[0]; !v.AssumedOn || st.EffectiveTargets[fmt.Sprint(room.ID)] != 22 ||
		len(st.Rooms[fmt.Sprint(room.ID)].HistoryC) != 2 {
		t.Fatalf("status %+v", st)
	}

	// An offline IR board is reported, never transmitted to.
	m.CorrectState(ac.ID, false)
	fb.online[B1] = false
	c.Sleep(600)
	m.Sample()
	if len(fb.sent("send")) != 1 || m.Status().Devices[0].Reason != "IR board offline" {
		t.Fatalf("offline board: %+v", m.Status().Devices[0])
	}

	// Disabling auto control clears runtime tracking (the power estimate stays).
	m.SetControlEnabled(false)
	if v := m.Status().Devices[0]; v.Reason != "" || v.Verification != "OFF" || !v.Tracked {
		t.Fatalf("after disabling: %+v", v)
	}
}

func TestLearningResetAndPersistence(t *testing.T) {
	m, fb, _, _, ac := setup(t)
	m.stateOf(&ac, func(s *controlState) { s.Cycles = 4; s.Rate = 3 })
	m.learnMu.Lock()
	m.learning.Update(m.snapshot(), m.stateOf, 0, true)
	m.learnMu.Unlock()
	m2, _ := open(t, m.dir, fb)
	var cycles int
	m2.stateOf(&ac, func(s *controlState) { cycles = s.Cycles })
	if cycles != 4 {
		t.Fatalf("learning not reloaded: %d", cycles)
	}
	d := must[home.Device](t)(m2.ResetLearning(ac.ID))
	m2.stateOf(&d, func(s *controlState) { cycles = s.Cycles })
	if d.Generation != 2 || cycles != 0 {
		t.Fatalf("reset: gen %d cycles %d", d.Generation, cycles)
	}
	b, _ := os.ReadFile(filepath.Join(m.dir, "learning.json"))
	var saved map[string]any
	json.Unmarshal(b, &saved)
	if rows := saved["rows"].(map[string]any); len(rows) != 0 {
		t.Fatalf("reset row still saved: %s", b)
	}
}

// Many rooms are sampled in parallel; run with -race.
func TestManyRoomsConcurrently(t *testing.T) {
	fb := newFakeBoards()
	var slow sync.WaitGroup
	fb.reply = func(r request) (map[string]any, error) {
		if r.command == "learn" {
			return map[string]any{"ok": true, "symbols": validFrame()}, nil
		}
		time.Sleep(20 * time.Millisecond) // a board answering slowly
		return map[string]any{"ok": true}, nil
	}
	m, _ := open(t, t.TempDir(), fb)
	const rooms = 60
	for i := 0; i < rooms; i++ {
		id := fmt.Sprintf("%012x", i+1)
		fb.online[id] = true
		fb.setTemp(id, 27)
		must[home.Board](t)(m.AdoptBoard(id, "b"))
		r := must[RoomView](t)(m.CreateRoom(fmt.Sprint("room", i), &id))
		d := must[home.Device](t)(m.CreateDevice(r.ID, "AC", "", nil))
		must[home.Device](t)(m.Learn(context.Background(), d.ID, "on"))
		must[home.Device](t)(m.Learn(context.Background(), d.ID, "off"))
		must[home.Device](t)(m.SetCommandRole(d.ID, "on", home.RolePowerOn, 0))
		must[home.Device](t)(m.SetCommandRole(d.ID, "off", home.RolePowerOff, 0))
		must[home.Device](t)(m.SetThermalEffect(d.ID, home.EffectCools))
	}
	m.SetControlEnabled(true)
	start := time.Now()
	slow.Add(1)
	go func() { // API reads while the loop runs
		defer slow.Done()
		for i := 0; i < 20; i++ {
			m.Status()
			m.Boards()
			m.Rooms()
		}
	}()
	m.Sample()
	slow.Wait()
	if n := len(fb.sent("send")); n != rooms {
		t.Fatalf("%d sends for %d rooms", n, rooms)
	}
	if el := time.Since(start); el > time.Duration(rooms)*20*time.Millisecond/4 {
		t.Fatalf("rooms not sampled in parallel: %v", el)
	}
}

type controlState = control.State
