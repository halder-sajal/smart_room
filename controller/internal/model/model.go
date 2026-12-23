// Package model owns the configuration (boards, rooms, devices, commands),
// runs one controller per room and exposes the operations the HTTP API uses.
//
// Locking: mu guards the configuration and is never held while waiting on a
// board. Each room has its own lock around its controller, so rooms are
// sampled in parallel and a slow or offline board only delays its own room.
package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"miniclimate/internal/bridge"
	"miniclimate/internal/control"
	"miniclimate/internal/home"
	"miniclimate/internal/ir"
	"miniclimate/internal/live"
	"miniclimate/internal/store"
)

const (
	MaxRooms         = 500
	MaxDevices       = 2000
	MaxBoards        = 1000
	MaxCommands      = 24
	MaxEvents        = 200
	Interval         = 30 * time.Second // fixed: the algorithm's windows count samples
	sampleConcurrent = 32
	MaxLiveClients   = 100
)

// UserError is a rejected request (HTTP 400). Other errors are 503.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

func userErr(format string, args ...any) error { return &UserError{fmt.Sprintf(format, args...)} }

// Boards is what the model needs from the MQTT bridge.
type Boards interface {
	Online(id string) bool
	Known(id string) bool
	Reading(id string) home.Reading
	Snapshot() map[string]bridge.Status
	Request(ctx context.Context, id, command string, payload map[string]any, timeout time.Duration) (map[string]any, error)
	Forget(id string)
}

type roomCtl struct {
	mu sync.Mutex
	c  *control.Controller
}

type event struct {
	at  time.Time
	msg string
}

// Frames stores learned IR frames by number.
type Frames interface {
	Save(n int, raw []byte) error
	Load(n int) ([]byte, error)
	Discard(n int)
}

// Settings are the tunables of a model (config.yml).
type Settings struct {
	Params       control.Params
	SendTimeout  time.Duration
	LearnTimeout time.Duration
	// Reported by GET /api/config only (they are applied elsewhere).
	SensorStale time.Duration
	HistoryDays int
	Source      string // the config file loaded, "" for defaults
}

func DefaultSettings() Settings {
	return Settings{Params: control.DefaultParams(), SendTimeout: 5 * time.Second, LearnTimeout: 15 * time.Second,
		SensorStale: 60 * time.Second}
}

type Model struct {
	// Echo, if set, also receives every activity entry (e.g. log.Print).
	Echo func(string)

	settings Settings
	live     *live.Hub

	dir    string
	boards Boards
	db     *store.Store
	frames Frames
	clock  control.Clock
	wall   func() time.Time

	manualMu sync.Mutex
	manual   map[int]bool // devices whose send in progress is a manual one

	mu      sync.Mutex
	data    *home.Data
	rooms   map[int]*roomCtl
	targets map[string]float64

	learnMu  sync.Mutex
	learning *control.LearningStore

	eventsMu sync.Mutex
	events   []event

	sampleMu sync.Mutex
}

type realClock struct{ start time.Time }

func (c realClock) Now() float64    { return time.Since(c.start).Seconds() }
func (c realClock) Sleep(s float64) { time.Sleep(time.Duration(s * float64(time.Second))) }

// RealClock is monotonic seconds since process start.
func RealClock() control.Clock { return realClock{time.Now()} }

const DBName = "miniclimate.db"

// Open loads the state from dir/miniclimate.db, importing a Python-era
// settings.json (with learning.json and ir<N>.bin) the first time. Auto
// control always starts disabled: settings from a previous run cannot arm a
// transmitter.
func Open(dir string, boards Boards, clock control.Clock) (*Model, error) {
	return OpenWith(dir, boards, clock, DefaultSettings())
}

// OpenWith is Open with tunables; settings.Params must be valid.
func OpenWith(dir string, boards Boards, clock control.Clock, settings Settings) (*Model, error) {
	if err := settings.Params.Validate(); err != nil {
		return nil, err
	}
	m := &Model{settings: settings, live: live.New(MaxLiveClients, 256), dir: dir, boards: boards, clock: clock, wall: time.Now, manual: map[int]bool{},
		rooms: map[int]*roomCtl{}, targets: map[string]float64{}}
	db, err := store.Open(filepath.Join(dir, DBName), m.Log)
	if err != nil {
		return nil, err
	}
	m.db, m.frames = db, db
	if err := m.importLegacy(); err != nil {
		db.Close()
		return nil, err
	}
	if m.data, err = db.LoadConfig(); err != nil {
		db.Close()
		return nil, err
	}
	m.data.Enabled = false
	m.learning = control.LoadLearning(db, m.data, m.stateOf, m.Log)
	return m, nil
}

// importLegacy moves a file-based state directory into an empty database and
// then moves the old files to imported-json/, so they are never imported twice.
func (m *Model) importLegacy() error {
	settings := filepath.Join(m.dir, "settings.json")
	b, err := os.ReadFile(settings)
	if os.IsNotExist(err) || m.db.HasConfig() {
		return nil
	}
	if err != nil {
		return err
	}
	var d home.Data
	if err := json.Unmarshal(b, &d); err != nil {
		return fmt.Errorf("settings.json: %w", err)
	}
	legacy := store.Legacy{Settings: b, Frames: map[int][]byte{}}
	learnPath := filepath.Join(m.dir, "learning.json")
	if rows, err := (control.LearningFile{Path: learnPath}).LoadLearning(); err == nil {
		legacy.Learning = rows
	}
	files := ir.Store{Dir: m.dir}
	moved := []string{settings, learnPath}
	for _, dev := range d.Devices {
		for _, c := range dev.Commands {
			if raw, err := files.Load(c.Frame); err == nil {
				legacy.Frames[c.Frame] = raw
			} else {
				m.Log(fmt.Sprintf("Import: %s · %s has no usable IR frame", dev.Name, c.Label))
			}
			moved = append(moved, filepath.Join(m.dir, fmt.Sprintf("ir%d.bin", c.Frame)))
		}
	}
	if err := m.db.Import(legacy); err != nil {
		return fmt.Errorf("import settings.json: %w", err)
	}
	old := filepath.Join(m.dir, "imported-json")
	os.MkdirAll(old, 0o755)
	for _, p := range moved {
		os.Rename(p, filepath.Join(old, filepath.Base(p)))
	}
	m.Log(fmt.Sprintf("Imported %d rooms and %d devices from settings.json", len(d.Rooms), len(d.Devices)))
	return nil
}

// Settings are the tunables in effect.
func (m *Model) Settings() Settings { return m.settings }

// Dir is the state directory.
func (m *Model) Dir() string { return m.dir }

// Store gives the API access to history and export.
func (m *Model) Store() *store.Store { return m.db }

// Close flushes history and closes the database.
func (m *Model) Close() error { return m.db.Close() }

// Log adds an entry to the activity list.
func (m *Model) Log(msg string) {
	if m.Echo != nil {
		m.Echo(msg)
	}
	at := m.wall()
	if m.db != nil {
		m.db.Event(at, msg)
	}
	m.live.Publish("activity", map[string]any{"message": msg, "ts_ms": at.UnixMilli()})
	m.eventsMu.Lock()
	defer m.eventsMu.Unlock()
	m.events = append([]event{{time.Now(), msg}}, m.events...)
	if len(m.events) > MaxEvents {
		m.events = m.events[:MaxEvents]
	}
}

func (m *Model) room(id int) *roomCtl {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.roomLocked(id)
}

func (m *Model) roomLocked(id int) *roomCtl {
	rc := m.rooms[id]
	if rc == nil {
		rc = &roomCtl{c: control.NewWithParams(&m.settings.Params, m.clock, transmitter{m}, m.Log)}
		m.rooms[id] = rc
	}
	return rc
}

func (m *Model) stateOf(d *home.Device, f func(*control.State)) {
	rc := m.room(d.RoomID)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	f(rc.c.State(d))
}

// transmitter sends a device's learned frame through its IR board.
type transmitter struct{ m *Model }

func (t transmitter) Ready(d *home.Device) error {
	if d.IRBoard == nil || *d.IRBoard == "" {
		return errors.New("No IR board assigned")
	}
	if !t.m.boards.Online(*d.IRBoard) {
		return errors.New("IR board offline")
	}
	return nil
}

func (t transmitter) Transmit(cmd *home.Command, d *home.Device) error {
	m := t.m
	start := m.wall()
	raw, err := m.frames.Load(cmd.Frame)
	if err == nil {
		_, err = m.boards.Request(context.Background(), *d.IRBoard, "send",
			map[string]any{"symbols": ir.Encode(raw), "repeat": 1}, m.settings.SendTimeout)
	}
	m.manualMu.Lock()
	source := "auto"
	if m.manual[d.ID] {
		source = "manual"
	}
	m.manualMu.Unlock()
	rec := store.Transmission{At: start, DeviceID: d.ID, RoomID: d.RoomID, BoardID: d.IRBoard, Label: cmd.Label,
		Role: cmd.Role, Level: cmd.Level, Source: source, OK: err == nil, Latency: m.wall().Sub(start)}
	if err != nil {
		rec.Error = err.Error()
	}
	m.mu.Lock()
	if r := m.data.Room(d.RoomID); r != nil {
		rc := *r
		m.mu.Unlock()
		rec.TempC = m.reading(&rc).TempC
	} else {
		m.mu.Unlock()
	}
	m.db.Transmission(rec)
	return err
}

func (m *Model) reading(r *home.Room) home.Reading {
	if r.SensorBoard == nil || *r.SensorBoard == "" {
		return home.Reading{}
	}
	return m.boards.Reading(*r.SensorBoard)
}

func (m *Model) snapshot() *home.Data {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data.Clone()
}

// Sample runs one control pass over every room, in parallel.
func (m *Model) Sample() {
	m.sampleMu.Lock() // passes never overlap
	defer m.sampleMu.Unlock()
	data := m.snapshot()
	byRoom := map[int][]home.Device{}
	for _, d := range data.Devices {
		byRoom[d.RoomID] = append(byRoom[d.RoomID], d)
	}
	var wg sync.WaitGroup
	var tmu sync.Mutex
	targets := map[string]float64{}
	sem := make(chan struct{}, sampleConcurrent)
	for _, room := range data.Rooms {
		wg.Add(1)
		sem <- struct{}{}
		go func(room home.Room) {
			defer wg.Done()
			defer func() { <-sem }()
			sub := &home.Data{Rooms: []home.Room{room}, Devices: byRoom[room.ID], Enabled: data.Enabled, Options: data.Options}
			if sub.Devices == nil {
				sub.Devices = []home.Device{}
			}
			reading := m.reading(&room)
			rc := m.room(room.ID)
			rc.mu.Lock()
			now := m.clock.Now()
			rc.c.Sample(sub, reading, now)
			t := rc.c.Targets
			m.record(rc, &room, sub, reading, now)
			rc.mu.Unlock()
			tmu.Lock()
			for k, v := range t {
				targets[k] = v
			}
			tmu.Unlock()
		}(room)
	}
	wg.Wait()
	m.mu.Lock()
	m.targets = targets
	m.mu.Unlock()
	m.publishStatus()
	m.learnMu.Lock()
	m.learning.Update(data, m.stateOf, m.clock.Now(), false)
	m.learnMu.Unlock()
}

// record appends what one room pass saw and decided to the history.
// The caller holds rc.mu.
func (m *Model) record(rc *roomCtl, room *home.Room, sub *home.Data, reading home.Reading, now float64) {
	at := m.wall()
	rs := store.RoomSample{At: at, RoomID: room.ID, SensorBoard: room.SensorBoard, Valid: reading.Valid,
		TempC: reading.TempC, Humidity: reading.HumidityPct, AgeS: reading.AgeS, TargetC: room.TargetC,
		RoomEnabled: room.Enabled, ControlEnabled: sub.Enabled, CheckingJump: rc.c.Candidate != nil}
	if v, ok := rc.c.Targets[strconv.Itoa(room.ID)]; ok {
		rs.EffectiveTargetC = &v
	}
	m.db.RoomSample(rs)
	for i := range sub.Devices {
		d := &sub.Devices[i]
		v := rc.c.State(d).View(d, now)
		ds := store.DeviceSample{At: at, DeviceID: d.ID, RoomID: d.RoomID, ThermalEffect: v.ThermalEffect,
			Enabled: v.Enabled, Tracked: v.Tracked, AssumedOn: v.AssumedOn, IRError: v.IRError, Speed: v.Speed,
			DurationS: v.DurationS, Retries: v.Retries, OffRetries: v.OffRetries, Cycles: v.Cycles,
			Verification: v.Verification, Reason: v.Reason, LastCommand: v.LastCommand, RateCH: v.RateCH,
			TypicalCH: v.TypicalCH, CoastC: v.CoastC, RestartC: v.RestartC, ETAMin: v.ETAMin, DeltaC: v.DeltaC,
			StartC: v.StartC, RuntimeS: v.Usage.RuntimeS, Starts: v.Usage.Starts}
		if v.Forecast != nil {
			ds.ForecastMin = home.Ptr(v.Forecast.Minutes)
		}
		m.db.DeviceSample(ds)
	}
}

// Prune deletes history older than keep, if keep > 0.
func (m *Model) Prune(keep time.Duration) {
	if keep <= 0 {
		return
	}
	if n, err := m.db.Prune(keep); err != nil {
		m.Log("Could not prune history: " + err.Error())
	} else if n > 0 {
		m.Log(fmt.Sprintf("Pruned %d history rows older than %s", n, keep))
	}
}

// Run samples every 30 s until ctx is done.
func (m *Model) Run(ctx context.Context) {
	tick := time.NewTicker(Interval)
	defer tick.Stop()
	for {
		m.safeSample()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (m *Model) safeSample() {
	defer func() {
		if r := recover(); r != nil {
			m.Log(fmt.Sprintf("Control loop error: %v", r))
		}
	}()
	m.Sample()
}

// ---- persistence and mutation ----------------------------------------------

func (m *Model) commitLocked(data *home.Data) error {
	if err := m.db.SaveConfig(data); err != nil {
		return err
	}
	m.data = data
	return nil
}

// effects are actions run after a successful commit.
type effects struct {
	resetLearning []int // device ids
	discard       []int // frame numbers
	forgetDevice  []int
	resetHistory  []int // room ids
	forgetBoard   string
}

// mutate applies f to a copy of the configuration and commits it.
func (m *Model) mutate(what string, f func(d *home.Data, fx *effects) error) error {
	var fx effects
	m.mu.Lock()
	data := m.data.Clone()
	if err := f(data, &fx); err != nil {
		m.mu.Unlock()
		return err
	}
	if err := m.commitLocked(data); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	for _, id := range fx.resetLearning {
		if d := data.Device(id); d != nil {
			m.stateOf(d, func(s *control.State) { s.Clear(); s.ResetLearning() })
		}
	}
	if len(fx.resetLearning) > 0 {
		m.learnMu.Lock()
		m.learning.Update(data, m.stateOf, m.clock.Now(), true)
		m.learnMu.Unlock()
	}
	for _, n := range fx.discard {
		m.frames.Discard(n)
	}
	for _, id := range fx.forgetDevice {
		m.mu.Lock()
		rcs := make([]*roomCtl, 0, len(m.rooms))
		for _, rc := range m.rooms {
			rcs = append(rcs, rc)
		}
		m.mu.Unlock()
		for _, rc := range rcs {
			rc.mu.Lock()
			delete(rc.c.States, id)
			rc.mu.Unlock()
		}
	}
	for _, id := range fx.resetHistory {
		rc := m.room(id)
		rc.mu.Lock()
		rc.c.History, rc.c.Candidate = nil, nil
		rc.mu.Unlock()
	}
	if fx.forgetBoard != "" && !m.boards.Online(fx.forgetBoard) {
		m.boards.Forget(fx.forgetBoard)
	}
	if !data.Enabled {
		m.mu.Lock()
		rcs := make([]*roomCtl, 0, len(m.rooms))
		for _, rc := range m.rooms {
			rcs = append(rcs, rc)
		}
		m.mu.Unlock()
		for _, rc := range rcs {
			rc.mu.Lock()
			for _, s := range rc.c.States {
				s.Clear()
			}
			rc.mu.Unlock()
		}
	}
	m.Log("Updated " + what)
	m.live.Publish("changed", map[string]string{"resource": what})
	return nil
}

// publishStatus pushes the control status, if anyone is listening.
func (m *Model) publishStatus() {
	if m.live.Subscribers() > 0 {
		m.live.Publish("status", m.Status())
	}
}

// Live is the event stream for browsers.
func (m *Model) Live() *live.Hub { return m.live }

// Recorder records board history and pushes it live (give it to the bridge).
func (m *Model) Recorder() bridge.Recorder { return recorder{m} }

type recorder struct{ m *Model }

func (r recorder) Telemetry(at time.Time, board string, body map[string]any) {
	r.m.db.Telemetry(at, board, body)
	ok, _ := body["ok"].(bool)
	r.m.live.Publish("telemetry", map[string]any{"board_id": board, "ts_ms": at.UnixMilli(), "ok": ok,
		"temp_c": body["t"], "humidity_pct": body["rh"]})
}

func (r recorder) BoardStatus(at time.Time, board string, online bool) {
	r.m.db.BoardStatus(at, board, online)
	r.m.live.Publish("board", map[string]any{"board_id": board, "ts_ms": at.UnixMilli(), "online": online})
}

func nameOf(s string) (string, error) {
	s = trim(s)
	if s == "" || len(s) > 31 || !utf8.ValidString(s) {
		return "", userErr("Use a name of 1 to 31 bytes")
	}
	return s, nil
}

func trim(s string) string {
	start, end := 0, len(s)
	for start < end && isSpace(s[start]) {
		start++
	}
	for end > start && isSpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func adopted(d *home.Data, board *string) (*string, error) {
	if board == nil || *board == "" {
		return nil, nil
	}
	if d.Board(*board) == nil {
		return nil, userErr("Add the board first")
	}
	return home.Ptr(*board), nil
}

func sensorFree(d *home.Data, board *string, roomID int) error {
	if board == nil {
		return nil
	}
	for _, r := range d.Rooms {
		if r.SensorBoard != nil && *r.SensorBoard == *board && r.ID != roomID {
			return userErr("That board is already the sensor for another room")
		}
	}
	return nil
}

func findRoom(d *home.Data, id int) (*home.Room, error) {
	if r := d.Room(id); r != nil {
		return r, nil
	}
	return nil, userErr("Unknown room")
}

func findDevice(d *home.Data, id int) (*home.Device, error) {
	if dev := d.Device(id); dev != nil {
		return dev, nil
	}
	return nil, userErr("Unknown device")
}

func findCommand(dev *home.Device, label string) (*home.Command, int, error) {
	for i := range dev.Commands {
		if dev.Commands[i].Label == label {
			return &dev.Commands[i], i, nil
		}
	}
	return nil, -1, userErr("Unknown command")
}

// ---- views -------------------------------------------------------------------

type RoomView struct {
	home.Room
	Reading home.Reading `json:"reading"`
}

type BoardView struct {
	ID        string       `json:"id"`
	Name      *string      `json:"name"`
	Adopted   bool         `json:"adopted"`
	Online    bool         `json:"online"`
	Info      bridge.Info  `json:"info"`
	Reading   home.Reading `json:"reading"`
	SensorFor []int        `json:"sensor_for"`
	IRFor     []int        `json:"ir_for"`
}

type RoomStatus struct {
	HistoryC     []float64 `json:"history_c"`
	CheckingJump bool      `json:"checking_jump"`
}

type Status struct {
	Options          home.Options          `json:"options"`
	EffectiveTargets map[string]float64    `json:"effective_targets"`
	Enabled          bool                  `json:"enabled"`
	Rooms            map[string]RoomStatus `json:"rooms"`
	IntervalS        int                   `json:"interval_s"`
	Devices          []control.View        `json:"devices"`
}

type Event struct {
	Message string `json:"message"`
	AgoS    int    `json:"ago_s"`
}

func (m *Model) roomView(r home.Room) RoomView { return RoomView{r, m.reading(&r)} }

func (m *Model) Rooms() []RoomView {
	data := m.snapshot()
	out := make([]RoomView, 0, len(data.Rooms))
	for _, r := range data.Rooms {
		out = append(out, m.roomView(r))
	}
	return out
}

func (m *Model) Room(id int) (RoomView, error) {
	data := m.snapshot()
	r, err := findRoom(data, id)
	if err != nil {
		return RoomView{}, err
	}
	return m.roomView(*r), nil
}

func (m *Model) Devices(roomID *int) []home.Device {
	data := m.snapshot()
	out := []home.Device{}
	for _, d := range data.Devices {
		if roomID == nil || d.RoomID == *roomID {
			out = append(out, d)
		}
	}
	return out
}

func (m *Model) Device(id int) (home.Device, error) {
	data := m.snapshot()
	d, err := findDevice(data, id)
	if err != nil {
		return home.Device{}, err
	}
	return *d, nil
}

func (m *Model) Sensor(roomID int) (home.Reading, error) {
	data := m.snapshot()
	r, err := findRoom(data, roomID)
	if err != nil {
		return home.Reading{}, err
	}
	return m.reading(r), nil
}

func (m *Model) Boards() []BoardView {
	data := m.snapshot()
	live := m.boards.Snapshot()
	ids := map[string]bool{}
	for id := range live {
		ids[id] = true
	}
	for _, b := range data.Boards {
		ids[b.ID] = true
	}
	sorted := make([]string, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	slices.Sort(sorted)
	out := make([]BoardView, 0, len(sorted))
	for _, id := range sorted {
		v := BoardView{ID: id, Info: bridge.Info{}, SensorFor: []int{}, IRFor: []int{}, Reading: m.boards.Reading(id)}
		if s, ok := live[id]; ok {
			v.Online, v.Info = s.Online, s.Info
		}
		if b := data.Board(id); b != nil {
			v.Name, v.Adopted = home.Ptr(b.Name), true
		}
		for _, r := range data.Rooms {
			if r.SensorBoard != nil && *r.SensorBoard == id {
				v.SensorFor = append(v.SensorFor, r.ID)
			}
		}
		for _, d := range data.Devices {
			if d.IRBoard != nil && *d.IRBoard == id {
				v.IRFor = append(v.IRFor, d.ID)
			}
		}
		out = append(out, v)
	}
	return out
}

func (m *Model) Status() Status {
	data := m.snapshot()
	now := m.clock.Now()
	st := Status{Options: data.Options, Enabled: data.Enabled, IntervalS: int(Interval.Seconds()),
		Rooms: map[string]RoomStatus{}, Devices: []control.View{}}
	m.mu.Lock()
	st.EffectiveTargets = make(map[string]float64, len(m.targets))
	for k, v := range m.targets {
		st.EffectiveTargets[k] = v
	}
	m.mu.Unlock()
	for _, r := range data.Rooms {
		rc := m.room(r.ID)
		rc.mu.Lock()
		hist := append([]float64{}, rc.c.History...)
		st.Rooms[strconv.Itoa(r.ID)] = RoomStatus{HistoryC: hist, CheckingJump: rc.c.Candidate != nil}
		rc.mu.Unlock()
	}
	for i := range data.Devices {
		d := &data.Devices[i]
		m.stateOf(d, func(s *control.State) { st.Devices = append(st.Devices, s.View(d, now)) })
	}
	return st
}

func (m *Model) Events() []Event {
	m.eventsMu.Lock()
	defer m.eventsMu.Unlock()
	out := make([]Event, 0, len(m.events))
	for _, e := range m.events {
		out = append(out, Event{e.msg, max(0, int(time.Since(e.at).Seconds()))})
	}
	return out
}

func (m *Model) ControlEnabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data.Enabled
}

// ---- operations ------------------------------------------------------------------

func (m *Model) SetControlEnabled(on bool) error {
	return m.mutate("control/enabled", func(d *home.Data, _ *effects) error { d.Enabled = on; return nil })
}

func (m *Model) SetOption(key string, on bool) error {
	return m.mutate("control/options", func(d *home.Data, _ *effects) error {
		switch key {
		case "adaptive":
			d.Adaptive = on
		case "comfort":
			d.Comfort = on
		case "coordinate":
			d.Coordinate = on
		case "eco":
			d.Eco = on
		default:
			return userErr("Choose one control option")
		}
		return nil
	})
}

func (m *Model) AdoptBoard(id, name string) (home.Board, error) {
	var out home.Board
	err := m.mutate("boards/"+id+"/adopt", func(d *home.Data, _ *effects) error {
		if d.Board(id) != nil {
			return userErr("Board already added")
		}
		if len(d.Boards) >= MaxBoards {
			return userErr("Board limit reached")
		}
		if !m.boards.Known(id) {
			return userErr("Unknown board")
		}
		n, err := nameOf(name)
		if err != nil {
			return err
		}
		out = home.Board{ID: id, Name: n}
		d.Boards = append(d.Boards, out)
		return nil
	})
	return out, err
}

func (m *Model) RenameBoard(id, name string) (home.Board, error) {
	var out home.Board
	err := m.mutate("boards/"+id+"/name", func(d *home.Data, _ *effects) error {
		b := d.Board(id)
		if b == nil {
			return userErr("Unknown board")
		}
		n, err := nameOf(name)
		if err != nil {
			return err
		}
		b.Name = n
		out = *b
		return nil
	})
	return out, err
}

func (m *Model) IdentifyBoard(ctx context.Context, id string) error {
	if !m.boards.Online(id) {
		return userErr("Board offline")
	}
	_, err := m.boards.Request(ctx, id, "identify", nil, m.settings.SendTimeout)
	return err
}

func (m *Model) ForgetBoard(id string) error {
	return m.mutate("boards/"+id, func(d *home.Data, fx *effects) error {
		for _, r := range d.Rooms {
			if r.SensorBoard != nil && *r.SensorBoard == id {
				return userErr("Board is in use by a room or device")
			}
		}
		for _, dev := range d.Devices {
			if dev.IRBoard != nil && *dev.IRBoard == id {
				return userErr("Board is in use by a room or device")
			}
		}
		i := slices.IndexFunc(d.Boards, func(b home.Board) bool { return b.ID == id })
		if i >= 0 {
			d.Boards = slices.Delete(d.Boards, i, i+1)
		} else if m.boards.Online(id) {
			return userErr("Board is online")
		}
		fx.forgetBoard = id
		return nil
	})
}

// CreateRoom adds a room. It needs a sensor board: the room follows its
// readings, and its devices send IR from it unless told otherwise.
func (m *Model) CreateRoom(name string, sensor *string) (RoomView, error) {
	var out home.Room
	err := m.mutate("rooms", func(d *home.Data, _ *effects) error {
		if len(d.Rooms) >= MaxRooms {
			return userErr("Item limit reached")
		}
		n, err := nameOf(name)
		if err != nil {
			return err
		}
		s, err := adopted(d, sensor)
		if err != nil {
			return err
		}
		if s == nil {
			return userErr("Choose the board for this room")
		}
		if err := sensorFree(d, s, 0); err != nil {
			return err
		}
		d.Seq++
		out = home.Room{ID: d.Seq, Name: n, Enabled: true, TargetC: 22, SensorBoard: s}
		d.Rooms = append(d.Rooms, out)
		return nil
	})
	if err != nil {
		return RoomView{}, err
	}
	return m.roomView(out), nil
}

func (m *Model) updateRoom(id int, what string, f func(d *home.Data, r *home.Room, fx *effects) error) (RoomView, error) {
	var out home.Room
	err := m.mutate(fmt.Sprintf("rooms/%d/%s", id, what), func(d *home.Data, fx *effects) error {
		r, err := findRoom(d, id)
		if err != nil {
			return err
		}
		if err := f(d, r, fx); err != nil {
			return err
		}
		out = *r
		return nil
	})
	if err != nil {
		return RoomView{}, err
	}
	return m.roomView(out), nil
}

func (m *Model) SetRoomEnabled(id int, on bool) (RoomView, error) {
	return m.updateRoom(id, "enabled", func(_ *home.Data, r *home.Room, _ *effects) error { r.Enabled = on; return nil })
}

func (m *Model) SetManualLock(id int, locked bool) (RoomView, error) {
	return m.updateRoom(id, "manual_locked", func(_ *home.Data, r *home.Room, _ *effects) error { r.ManualLocked = locked; return nil })
}

func (m *Model) AdjustTarget(id int, delta float64) (RoomView, error) {
	return m.updateRoom(id, "target", func(_ *home.Data, r *home.Room, _ *effects) error {
		if delta != -1 && delta != 1 && delta != -.5 && delta != .5 {
			return userErr("Invalid step")
		}
		r.TargetC = m.settings.Params.ClampTarget(r.TargetC + delta)
		return nil
	})
}

func (m *Model) SetRoomSensor(id int, board *string) (RoomView, error) {
	return m.updateRoom(id, "sensor", func(d *home.Data, r *home.Room, fx *effects) error {
		s, err := adopted(d, board)
		if err != nil {
			return err
		}
		if err := sensorFree(d, s, id); err != nil {
			return err
		}
		if !equalPtr(r.SensorBoard, s) {
			r.SensorBoard = s
			fx.resetHistory = append(fx.resetHistory, id)
		}
		return nil
	})
}

func equalPtr(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func (m *Model) DeleteRoom(id int) error {
	err := m.mutate(fmt.Sprintf("rooms/%d", id), func(d *home.Data, _ *effects) error {
		i := slices.IndexFunc(d.Rooms, func(r home.Room) bool { return r.ID == id })
		if i < 0 {
			return userErr("Unknown room")
		}
		if slices.ContainsFunc(d.Devices, func(dev home.Device) bool { return dev.RoomID == id }) {
			return userErr("Remove the room's devices first")
		}
		d.Rooms = slices.Delete(d.Rooms, i, i+1)
		return nil
	})
	if err == nil {
		m.mu.Lock()
		delete(m.rooms, id)
		m.mu.Unlock()
	}
	return err
}

// CreateDevice adds a device to a room. effect is what it does to the room
// (home.Effects); empty means home.EffectNone. irBoard defaults to the room's
// sensor board, and one of the two is needed.
func (m *Model) CreateDevice(roomID int, name, typ string, irBoard *string, effect string) (home.Device, error) {
	if effect == "" {
		effect = home.EffectNone
	}
	var out home.Device
	err := m.mutate("devices", func(d *home.Data, _ *effects) error {
		if len(d.Devices) >= MaxDevices {
			return userErr("Item limit reached")
		}
		n, err := nameOf(name)
		if err != nil {
			return err
		}
		r, err := findRoom(d, roomID)
		if err != nil {
			return err
		}
		board := irBoard
		if board == nil || *board == "" {
			board = r.SensorBoard
		}
		b, err := adopted(d, board)
		if err != nil {
			return err
		}
		if b == nil {
			return userErr("Choose the board that sends its IR")
		}
		if !slices.Contains(home.Effects, effect) {
			return userErr("Unknown effect")
		}
		if t := []rune(typ); len(t) > 15 {
			typ = string(t[:15])
		}
		d.Seq++
		out = home.Device{ID: d.Seq, Name: n, Enabled: true, RoomID: roomID, Type: typ,
			Commands: []home.Command{}, ThermalEffect: effect, IRBoard: b}
		d.Devices = append(d.Devices, out)
		return nil
	})
	return out, err
}

func (m *Model) updateDevice(id int, what string, f func(d *home.Data, dev *home.Device, fx *effects) error) (home.Device, error) {
	var out home.Device
	err := m.mutate(fmt.Sprintf("devices/%d/%s", id, what), func(d *home.Data, fx *effects) error {
		dev, err := findDevice(d, id)
		if err != nil {
			return err
		}
		if err := f(d, dev, fx); err != nil {
			return err
		}
		out = *dev
		return nil
	})
	return out, err
}

func (m *Model) SetDeviceEnabled(id int, on bool) (home.Device, error) {
	return m.updateDevice(id, "enabled", func(_ *home.Data, dev *home.Device, _ *effects) error { dev.Enabled = on; return nil })
}

func (m *Model) SetThermalEffect(id int, effect string) (home.Device, error) {
	return m.updateDevice(id, "thermal_effect", func(_ *home.Data, dev *home.Device, fx *effects) error {
		if !slices.Contains(home.Effects, effect) {
			return userErr("Unknown effect")
		}
		if dev.ThermalEffect != effect {
			dev.ThermalEffect = effect
			dev.Generation++
			fx.resetLearning = append(fx.resetLearning, id)
		}
		return nil
	})
}

func (m *Model) ResetLearning(id int) (home.Device, error) {
	return m.updateDevice(id, "reset_learning", func(_ *home.Data, dev *home.Device, fx *effects) error {
		dev.Generation++
		fx.resetLearning = append(fx.resetLearning, id)
		return nil
	})
}

func (m *Model) SetIRBoard(id int, board *string) (home.Device, error) {
	return m.updateDevice(id, "ir_board", func(d *home.Data, dev *home.Device, _ *effects) error {
		b, err := adopted(d, board)
		if err != nil {
			return err
		}
		dev.IRBoard = b
		return nil
	})
}

func (m *Model) DeleteDevice(id int) error {
	return m.mutate(fmt.Sprintf("devices/%d", id), func(d *home.Data, fx *effects) error {
		i := slices.IndexFunc(d.Devices, func(dev home.Device) bool { return dev.ID == id })
		if i < 0 {
			return userErr("Unknown device")
		}
		for _, c := range d.Devices[i].Commands {
			fx.discard = append(fx.discard, c.Frame)
		}
		fx.forgetDevice = append(fx.forgetDevice, id)
		d.Devices = slices.Delete(d.Devices, i, i+1)
		return nil
	})
}

// manualAllowed gates the manual controls. Pausing a room only stops
// automatic control there, so a paused room's buttons still work; the manual
// lock and a disabled device block them.
func manualAllowed(r *home.Room, dev *home.Device) error {
	if r.ManualLocked || !dev.Enabled {
		return userErr("Manual controls locked or paused")
	}
	return nil
}

func (m *Model) SetCommandRole(id int, label, role string, level int) (home.Device, error) {
	return m.updateDevice(id, "commands/"+label+"/role", func(d *home.Data, dev *home.Device, _ *effects) error {
		r, err := findRoom(d, dev.RoomID)
		if err != nil {
			return err
		}
		if err := manualAllowed(r, dev); err != nil {
			return err
		}
		cmd, _, err := findCommand(dev, label)
		if err != nil {
			return err
		}
		if !slices.Contains(home.Roles, role) {
			return userErr("Unknown role")
		}
		if role != home.RoleSpeed {
			level = 0
		} else if level < 1 || level > 3 {
			return userErr("Choose speed 1, 2 or 3")
		}
		for i := range dev.Commands {
			c := &dev.Commands[i]
			if c != cmd && role != home.RoleNone && c.Role == role && c.Level == level {
				return userErr("That role is already assigned")
			}
		}
		cmd.Role, cmd.Level = role, level
		return nil
	})
}

func (m *Model) DeleteCommand(id int, label string) (home.Device, error) {
	return m.updateDevice(id, "commands/"+label, func(d *home.Data, dev *home.Device, fx *effects) error {
		r, err := findRoom(d, dev.RoomID)
		if err != nil {
			return err
		}
		if err := manualAllowed(r, dev); err != nil {
			return err
		}
		cmd, i, err := findCommand(dev, label)
		if err != nil {
			return err
		}
		fx.discard = append(fx.discard, cmd.Frame)
		dev.Commands = slices.Delete(dev.Commands, i, i+1)
		return nil
	})
}

func checkLabel(dev *home.Device, label string) error {
	if label == "" || len(label) > 31 || !utf8.ValidString(label) {
		return userErr("Use a label of 1 to 31 bytes")
	}
	if len(dev.Commands) >= MaxCommands || slices.ContainsFunc(dev.Commands, func(c home.Command) bool { return c.Label == label }) {
		return userErr("Duplicate label or command limit")
	}
	return nil
}

// Learn captures a remote button on the device's IR board and stores it.
// The configuration lock is not held while waiting for the button press.
// If ctx is cancelled (the browser gave up), the capture is discarded.
func (m *Model) Learn(ctx context.Context, id int, label string) (home.Device, error) {
	label = trim(label)
	m.mu.Lock()
	dev, err := findDevice(m.data, id)
	if err == nil {
		var r *home.Room
		if r, err = findRoom(m.data, dev.RoomID); err == nil {
			if err = manualAllowed(r, dev); err == nil {
				if err = checkLabel(dev, label); err == nil && (dev.IRBoard == nil || *dev.IRBoard == "") {
					err = userErr("Choose an IR board for this device")
				}
			}
		}
	}
	var board string
	if err == nil {
		board = *dev.IRBoard
	}
	m.mu.Unlock()
	if err != nil {
		return home.Device{}, err
	}
	if !m.boards.Online(board) {
		return home.Device{}, userErr("IR board offline")
	}
	lt := m.settings.LearnTimeout
	reply, err := m.boards.Request(ctx, board, "learn", map[string]any{"timeout_ms": lt.Milliseconds()}, lt+5*time.Second)
	if err != nil {
		var be *bridge.BoardError
		if errors.As(err, &be) && be.Code == "timeout" {
			return home.Device{}, userErr("No remote signal received")
		}
		return home.Device{}, err
	}
	sym, _ := reply["symbols"].(string)
	raw, err := ir.Decode(sym)
	if err != nil {
		return home.Device{}, userErr("Captured signal is not usable: %v", err)
	}
	if ctx.Err() != nil {
		m.Log("Scan cancelled · " + label + " discarded")
		return home.Device{}, ctx.Err()
	}
	var out home.Device
	err = m.mutate(fmt.Sprintf("devices/%d/learn", id), func(d *home.Data, _ *effects) error {
		dev, err := findDevice(d, id)
		if err != nil {
			return err
		}
		if err := checkLabel(dev, label); err != nil {
			return err
		}
		d.Seq++
		if err := m.frames.Save(d.Seq, raw); err != nil {
			return err
		}
		dev.Commands = append(dev.Commands, home.Command{Label: label, Frame: d.Seq, Role: home.RoleNone, Symbols: len(raw) / 4})
		out = *dev
		return nil
	})
	if err == nil {
		m.Log(out.Name + " · learned " + label)
	}
	return out, err
}

// Fire sends a learned command by hand and updates the estimate.
func (m *Model) Fire(id int, label string) error {
	data := m.snapshot()
	dev, err := findDevice(data, id)
	if err != nil {
		return err
	}
	r, err := findRoom(data, dev.RoomID)
	if err != nil {
		return err
	}
	if err := manualAllowed(r, dev); err != nil {
		return err
	}
	cmd, _, err := findCommand(dev, trim(label))
	if err != nil {
		return err
	}
	temp := m.reading(r).TempC
	rc := m.room(r.ID)
	err = func() error {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		m.setManual(dev.ID, true)
		defer m.setManual(dev.ID, false) // runs before the unlock
		return rc.c.Manual(dev, r, cmd, temp, data.Enabled)
	}()
	m.publishStatus() // the estimate changed, even after a failed send
	if err != nil {
		return userErr("%s", err.Error())
	}
	return nil
}

func (m *Model) setManual(id int, on bool) {
	m.manualMu.Lock()
	defer m.manualMu.Unlock()
	if on {
		m.manual[id] = true
	} else {
		delete(m.manual, id)
	}
}

// CorrectState records the appliance's real power state without sending IR.
func (m *Model) CorrectState(id int, on bool) error {
	data := m.snapshot()
	dev, err := findDevice(data, id)
	if err != nil {
		return err
	}
	r, err := findRoom(data, dev.RoomID)
	if err != nil {
		return err
	}
	temp := m.reading(r).TempC
	m.stateOf(dev, func(s *control.State) { s.Power(on, temp, m.clock.Now()) })
	m.Log(dev.Name + " · estimate corrected")
	m.publishStatus()
	return nil
}
