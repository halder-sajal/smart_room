package control

import (
	"errors"
	"math"
	"strings"
	"testing"

	"miniclimate/internal/home"
)

// Line-by-line translation of the Python reference's test_control.py
// (itself a translation of the original firmware's test/control_host.c).

type sentCmd struct {
	at    float64
	role  string
	level int
}

type harness struct {
	t     *testing.T
	clock *fakeClock
	sent  []sentCmd
	lost  bool
	c     *Controller
	d     *home.Device
	s     *State
}

func (h *harness) Ready(*home.Device) error { return nil }
func (h *harness) Transmit(cmd *home.Command, d *home.Device) error {
	h.sent = append(h.sent, sentCmd{h.clock.t, cmd.Role, cmd.Level})
	if h.lost {
		return errors.New("[Errno 5] Input/output error")
	}
	return nil
}

func standardCommands() []home.Command {
	var out []home.Command
	for _, rc := range []struct {
		r string
		l int
	}{{home.RolePowerOn, 0}, {home.RolePowerOff, 0}, {home.RoleSpeed, 1}, {home.RoleSpeed, 2}, {home.RoleSpeed, 3}} {
		out = append(out, home.Command{Role: rc.r, Label: rc.r, Level: rc.l})
	}
	return out
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, clock: &fakeClock{}}
	h.reset(home.EffectCools)
	return h
}

func (h *harness) reset(effect string) {
	h.clock.t = 1000
	h.sent = nil
	h.lost = false
	h.c = New(h.clock, h, func(string) {})
	h.d = &home.Device{ID: 1, ThermalEffect: effect, Name: "test", Enabled: true, RoomID: 1, Commands: standardCommands()}
	h.s = h.c.State(h.d)
}

func (h *harness) tick(temp float64, target ...float64) {
	tg := 25.0
	if len(target) > 0 {
		tg = target[0]
	}
	h.clock.Sleep(30)
	if err := h.c.primary(h.d, h.s, temp, tg, h.clock.t); err != nil {
		h.t.Fatalf("primary: %v", err)
	}
}

func (h *harness) sample(data *home.Data, t float64, humidity ...float64) {
	hv := 55.0
	if len(humidity) > 0 {
		hv = humidity[0]
	}
	h.clock.Sleep(30)
	h.c.Sample(data, home.Reading{Valid: true, TempC: home.Ptr(t), HumidityPct: home.Ptr(hv)}, h.clock.t)
}

func expect(t *testing.T, ok bool, msg string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(msg, args...)
	}
}

func TestCyclesLearnAndStopEarly(t *testing.T) {
	h := newHarness(t)
	for _, direction := range []float64{-1, 1} {
		effect := home.EffectHeats
		if direction < 0 {
			effect = home.EffectCools
		}
		h.reset(effect)
		temp := 0.0
		for cycle := 0; cycle < 3; cycle++ {
			i := 0
			for ; i < 21; i++ {
				temp = 25 - direction*float64(20-i)*.05
				h.tick(temp)
				if i == 12 {
					expect(t, 3.9 < h.s.ETA && h.s.ETA < 4.1, "eta %v", h.s.ETA)
				}
				if !h.s.On {
					break
				}
			}
			want := 20
			if cycle == 2 {
				want = 18
			}
			expect(t, i == want && !h.s.On, "cycle %d stopped at %d", cycle, i)
			expect(t, h.s.Early == (cycle == 2), "early %v at cycle %d", h.s.Early, cycle)
			for j := 0; j < 10; j++ {
				step := .18
				if j < 3 {
					step = .05 * float64(j+1)
				}
				h.tick(temp + direction*step)
			}
			expect(t, h.s.Cycles == cycle+1 && math.Abs(h.s.Rate-6) < .01, "cycles %d rate %v", h.s.Cycles, h.s.Rate)
		}
		h.tick(25 - direction)
		expect(t, h.s.Learn, "learn after start")
		h.tick(25-direction, 25+direction)
		expect(t, !h.s.Learn, "target change stops learning")
	}
}

func TestRetryAndResponseStatuses(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < 66; i++ {
		h.tick(29)
	}
	expect(t, len(h.sent) == 2 && h.s.Status == "WARNING" && h.s.Retry == 1, "retry: %v %s", h.sent, h.s.Status)

	h.reset(home.EffectCools)
	for i := 0; i < 13; i++ {
		h.tick(30.6+float64(i)*.025, 28)
	}
	expect(t, h.s.Status == "OPPOSITE" && len(h.sent) == 1, "opposite: %s", h.s.Status)
	for i := 1; i < 13; i++ {
		h.tick(30.9-float64(i)*.08, 28)
	}
	expect(t, h.s.Status == "WORKING" && len(h.sent) == 1, "working: %s", h.s.Status)

	h.reset(home.EffectCools)
	for i := 0; i < 13; i++ {
		v := 30.9
		if i == 12 {
			v = 31.4
		}
		h.tick(v, 28)
	}
	expect(t, h.s.Status == "NO_RESPONSE", "no response: %s", h.s.Status)
}

func TestOffVerification(t *testing.T) {
	h := newHarness(t)
	for _, dropping := range []bool{true, false} {
		h.reset(home.EffectCools)
		for i := 0; i < 21; i++ {
			h.tick(29-float64(i)*.05, 28)
		}
		expect(t, h.s.Check && h.s.Status == "OFF_SETTLING", "settling: %s", h.s.Status)
		for i := 1; i < 21; i++ {
			v := 27.5
			if dropping {
				v = 28 - float64(i)*.03
			}
			h.tick(v, 28)
		}
		if dropping {
			expect(t, h.s.Status == "OFF_RETRYING" && len(h.sent) == 3 && h.s.Cycles == 0, "off retry: %s %d", h.s.Status, len(h.sent))
			for i := 21; i < 41; i++ {
				h.tick(28-float64(i)*.03, 28)
			}
			expect(t, h.s.Status == "OFF_WARNING" && len(h.sent) == 3, "off warning: %s", h.s.Status)
		} else {
			expect(t, h.s.Status == "OFF" && len(h.sent) == 2, "off: %s", h.s.Status)
		}
	}
}

func TestFanLadder(t *testing.T) {
	h := newHarness(t)
	h.reset(home.EffectCirculates)
	fan := func(temp, hum float64) {
		if err := h.c.fan(h.d, h.s, temp, hum, h.clock.t, 0); err != nil {
			t.Fatal(err)
		}
	}
	fan(27, 72)
	expect(t, h.s.Speed == 3 && h.sent[1].at-h.sent[0].at >= .5, "humid bump + IR gap: %v", h.sent)
	fan(27.9, 69)
	expect(t, len(h.sent) == 2, "hysteresis keeps speed")
	fan(21, 50)
	expect(t, h.s.On, "minimum cycle keeps fan on")
	h.clock.Sleep(300)
	fan(21, 50)
	expect(t, !h.s.On, "fan off after guard")
}

func TestJumpFilterAndSensorLoss(t *testing.T) {
	h := newHarness(t)
	data := &home.Data{Devices: []home.Device{*h.d}, Rooms: []home.Room{{ID: 1, TargetC: 25, Enabled: true}}, Enabled: true}
	for _, temp := range []float64{25, 28} {
		h.clock.Sleep(30)
		h.c.Sample(data, home.Reading{Valid: true, TempC: home.Ptr(temp)}, h.clock.t)
	}
	expect(t, h.c.Candidate != nil && len(h.sent) == 0, "jump held as candidate")
	h.clock.Sleep(30)
	h.c.Sample(data, home.Reading{Valid: true, TempC: home.Ptr(28.1)}, h.clock.t)
	expect(t, len(h.sent) == 1 && len(h.c.History) == 1, "confirmed jump: %v %v", h.sent, h.c.History)
	h.c.Sample(data, home.Reading{Valid: false}, h.clock.t)
	s := h.c.State(&data.Devices[0])
	expect(t, len(h.c.History) == 0 && !s.Learn, "invalid reading clears history")
}

func TestForecast(t *testing.T) {
	seq := func(start, step float64) []float64 {
		out := make([]float64, 11)
		for i := range out {
			out[i] = start + float64(i)*step
		}
		return out
	}
	f := forecastFit(seq(26, -.05), -1, .5, .18)
	expect(t, f != nil && f.Minutes == 5, "minutes %+v", f)
	f = forecastFit(seq(24, .05), 1, .1, .18)
	expect(t, f != nil && f.Stop, "stop %+v", f)
	expect(t, forecastFit(seq(25, 0), 1, .5, 0) == nil, "flat")
	zig := make([]float64, 11)
	for i := range zig {
		zig[i] = 25 + float64(i%2)*.5
	}
	expect(t, forecastFit(zig, 1, .5, 0) == nil, "noisy")
	expect(t, forecastFit(seq(26, -.05), 1, .5, 0) == nil, "wrong direction")
	f = forecastFit([]float64{29, 28.8, 28.6, 28.4, 28.2}, -1, .2, 0)
	expect(t, f != nil && f.Minutes == .5, "short window %+v", f)
}

func TestRestartBandAndComfort(t *testing.T) {
	h := newHarness(t)
	h.s.Cycles, h.s.RestS, h.s.Rebound, h.s.RunS = 2, 450, 9, 400
	expect(t, h.s.restartBand() == .75, "default band")
	h.s.Adaptive = true
	b := h.s.restartBand()
	expect(t, .65 <= b && b < .75, "adaptive band %v", b)
	h.s.Eco = true
	expect(t, h.s.restartBand() == .75, "eco keeps band for short cycles")
	h.tick(25.7)
	expect(t, len(h.sent) == 0, "inside band")
	h.tick(26)
	expect(t, len(h.sent) == 1, "outside band starts")
	for _, c := range []struct {
		target float64
		h      *float64
		on     bool
		want   float64
	}{{25, nil, true, 25}, {25, home.Ptr(110.0), true, 25}, {25, home.Ptr(80.0), false, 25},
		{25, home.Ptr(80.0), true, 24.5}, {25, home.Ptr(30.0), true, 25.25}, {10, home.Ptr(90.0), true, 10}} {
		expect(t, Comfort(c.target, c.h, c.on) == c.want, "comfort %+v", c)
	}
}

func TestCoordinationAndConflict(t *testing.T) {
	h := newHarness(t)
	fan := *h.d
	fan.ID, fan.ThermalEffect = 2, home.EffectCirculates
	data := &home.Data{Devices: []home.Device{fan, *h.d}, Rooms: []home.Room{{ID: 1, TargetC: 22, Enabled: true}},
		Enabled: true, Options: home.Options{Coordinate: true}}
	ac := &data.Devices[1]
	fanState := func() *State { return h.c.State(&data.Devices[0]) }
	h.sample(data, 22.9)
	expect(t, h.c.State(ac).On && fanState().Speed == 2, "AC on and fan assisting")
	var roles []string
	for _, s := range h.sent {
		roles = append(roles, s.role)
	}
	expect(t, strings.Join(roles, ",") == "power_on,power_on,speed", "order %v", roles)
	for i := 0; i < 10; i++ {
		h.sample(data, 22.9-.1*float64(i))
	}
	expect(t, !h.c.State(ac).On && fanState().Speed == 1, "AC off, fan circulating")
	for i := 0; i < 11; i++ {
		h.sample(data, 22)
	}
	expect(t, !fanState().On, "fan off after circulation")

	h.reset(home.EffectCools)
	heater := *h.d
	heater.ID, heater.RoomID, heater.ThermalEffect = 3, 2, home.EffectHeats
	data.Devices = []home.Device{*h.d, heater}
	data.Rooms = append(data.Rooms, home.Room{ID: 2, TargetC: 26, Enabled: true})
	h.sample(data, 24)
	expect(t, len(h.sent) == 0 && strings.Contains(h.c.State(&data.Devices[0]).Reason, "conflict"), "conflict blocks both")

	h.reset(home.EffectCirculates)
	h.d.Commands = h.d.Commands[:2]
	if err := h.c.fan(h.d, h.s, 29, 60, h.clock.t, 0); err != nil {
		t.Fatal(err)
	}
	expect(t, len(h.sent) == 1 && h.s.On && h.s.Speed == 0, "power-only fan")
}

func TestIRFaults(t *testing.T) {
	// A lost acknowledgement cannot be distinguished from a successful toggle.
	h := newHarness(t)
	data := &home.Data{Devices: []home.Device{*h.d}, Rooms: []home.Room{{ID: 1, TargetC: 25, Enabled: true}}, Enabled: true}
	s := h.c.State(&data.Devices[0])
	h.lost = true
	for i := 0; i < 15; i++ {
		h.sample(data, 28)
	}
	expect(t, len(h.sent) == 1 && h.sent[0].role == home.RolePowerOn && s.Fault != "" && !s.Known, "lost ack blocks retries")
	h.lost = false
	s.Power(false, home.Ptr(28.0), h.clock.t)
	h.sample(data, 28)
	expect(t, s.On && s.Fault == "", "correction resumes control")

	// A toggle-only unit needs a known state before automatic control.
	h.reset(home.EffectCools)
	data.Devices = []home.Device{*h.d}
	data.Devices[0].Commands = []home.Command{{Role: home.RolePower, Label: "p"}}
	s = h.c.State(&data.Devices[0])
	h.sample(data, 28)
	expect(t, len(h.sent) == 0, "unknown toggle state sends nothing")
	s.Power(false, home.Ptr(28.0), h.clock.t)
	for i := 0; i < 65; i++ {
		h.sample(data, 28)
	}
	expect(t, len(h.sent) == 1 && s.Status == "WARNING", "toggle cannot be retried: %s", s.Status)

	// Two active units in one room: response is ambiguous, no learning or retry.
	h.reset(home.EffectCools)
	second := *h.d
	second.ID = 2
	data.Devices = []home.Device{*h.d, second}
	s = h.c.State(&data.Devices[0])
	for i := 0; i < 65; i++ {
		h.sample(data, 28)
	}
	expect(t, len(h.sent) == 2 && s.Retry == 0 && !s.Learn && s.Forecast == nil, "ambiguous: %d sent", len(h.sent))
}

func TestUsage(t *testing.T) {
	var u Usage
	tr, fa := true, false
	u.Record(0, false, nil, false)
	u.Record(30, false, &tr, true)
	u.Record(60, true, &fa, false)
	u.Record(86410, true, nil, false)
	expect(t, u.Previous != nil && *u.Previous == Totals{RuntimeS: 86370, Starts: 1, OutsideS: 30, ObservedS: 60}, "previous %+v", u.Previous)
	expect(t, u.Totals().RuntimeS == 10, "current %+v", u.Totals())

	h := newHarness(t)
	h.reset(home.EffectCirculates)
	data := &home.Data{Devices: []home.Device{*h.d}, Rooms: []home.Room{{ID: 1, Enabled: true, TargetC: 28}},
		Enabled: true, Options: home.Options{Eco: true}}
	s := h.c.State(&data.Devices[0])
	h.sample(data, 28)
	expect(t, s.Speed == 2 && s.Usage.Starts == 1, "eco fan start: speed %d starts %d", s.Speed, s.Usage.Starts)
	h.sample(data, 28)
	expect(t, s.Usage.Runtime >= 29, "runtime %v", s.Usage.Runtime)
}

func TestFastResponseStillHonoursGuard(t *testing.T) {
	h := newHarness(t)
	for i, v := range []float64{29.12, 28.84, 28.30, 27.82, 27.50, 27.27, 27.05, 26.80, 26.64, 26.59, 26.50} {
		h.tick(v, 28)
		if i < 10 {
			expect(t, h.s.On, "guard keeps unit on at %d", i)
		}
	}
	expect(t, !h.s.On, "off after guard")
	for _, v := range []float64{26.95, 27.46, 27.85, 28.12, 28.32, 28.47} {
		h.tick(v, 28)
	}
	expect(t, h.s.Cycles == 1 && h.s.Rate > 12 && h.s.Coast == 0, "fast cycle learned: %+v", h.s.Learned)
}

// Accelerated two-day run (test_replay.py): IR gap and minimum cycle are never violated.
func TestTwoDayReplay(t *testing.T) {
	clock := &fakeClock{}
	last, lastPower := -10.0, -1000.0
	starts := 0
	tx := txFunc(func(cmd *home.Command) error {
		if clock.t-last < .5 {
			t.Fatalf("IR gap violated at %v", clock.t)
		}
		last = clock.t
		if strings.HasPrefix(cmd.Role, "power") {
			if clock.t-lastPower < 300 {
				t.Fatalf("minimum cycle violated at %v", clock.t)
			}
			lastPower = clock.t
		}
		if cmd.Role == home.RolePowerOn {
			starts++
		}
		return nil
	})
	data := &home.Data{
		Rooms: []home.Room{{ID: 1, Enabled: true, TargetC: 25}},
		Devices: []home.Device{{ID: 1, RoomID: 1, Name: "AC", ThermalEffect: home.EffectCools, Enabled: true,
			Commands: []home.Command{{Role: home.RolePowerOn, Label: home.RolePowerOn}, {Role: home.RolePowerOff, Label: home.RolePowerOff}}}},
		Enabled: true, Options: home.Options{Comfort: true, Adaptive: true, Eco: true, Coordinate: true},
	}
	c := New(clock, tx, func(string) {})
	s := c.State(&data.Devices[0])
	temp := 26.0
	for i := 0; i < 5761; i++ {
		clock.t += 30
		if s.On {
			temp -= .06
		} else {
			temp += .025
		}
		valid := !(500 <= i && i < 505)
		switch i {
		case 1200:
			data.Rooms[0].Enabled = false
		case 1204:
			data.Rooms[0].Enabled = true
		case 2000:
			data.Rooms[0].TargetC = 25.5
		}
		before := last
		c.Sample(data, home.Reading{Valid: valid, TempC: home.Ptr(temp), HumidityPct: home.Ptr(67.0)}, clock.t)
		if (!valid || !data.Rooms[0].Enabled) && last != before {
			t.Fatalf("sent while paused or without a reading at %d", i)
		}
		expect(t, len(c.History) <= 31 && len(s.Trend) <= 31 && len(s.Tail) <= 6, "bounded buffers")
	}
	expect(t, starts > 30 && s.Cycles > 20 && s.Usage.Previous.ObservedS == 86400, "starts %d cycles %d", starts, s.Cycles)
	expect(t, len(c.History) == 31 && s.Fault == "", "history full, no fault")
}

type txFunc func(cmd *home.Command) error

func (f txFunc) Ready(*home.Device) error                         { return nil }
func (f txFunc) Transmit(cmd *home.Command, _ *home.Device) error { return f(cmd) }

func TestReadyFailureKeepsEstimate(t *testing.T) {
	clock := &fakeClock{t: 1000}
	notReady := readyErr{errors.New("IR board offline")}
	c := New(clock, notReady, func(string) {})
	data := &home.Data{Devices: []home.Device{{ID: 1, RoomID: 1, Name: "AC", Enabled: true, ThermalEffect: home.EffectCools,
		Commands: standardCommands()}}, Rooms: []home.Room{{ID: 1, TargetC: 22, Enabled: true}}, Enabled: true}
	s := c.State(&data.Devices[0])
	s.Power(false, nil, clock.t)
	clock.t += 30
	c.Sample(data, home.Reading{Valid: true, TempC: home.Ptr(27.0)}, clock.t)
	expect(t, s.Known && s.Fault == "" && s.Status == "WARNING" && s.Reason == "IR board offline",
		"offline board: known=%v fault=%q status=%s reason=%q", s.Known, s.Fault, s.Status, s.Reason)
}

type readyErr struct{ err error }

func (r readyErr) Ready(*home.Device) error                   { return r.err }
func (r readyErr) Transmit(*home.Command, *home.Device) error { panic("must not transmit") }
