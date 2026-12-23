// Package control is the 30-second hysteresis controller. It is a faithful
// port of the Python reference (smart_thermostat's control.py): the golden
// tests in this package replay Python-recorded runs and require identical
// decisions, statuses and log lines.
package control

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"

	"miniclimate/internal/home"
)

// Clock is monotonic seconds. Sleep is used only for the 0.5 s IR gap.
type Clock interface {
	Now() float64
	Sleep(seconds float64)
}

// Transmitter sends one learned command. Ready must fail when nothing could be
// sent (no board, board offline), so the estimate is not marked unknown.
type Transmitter interface {
	Ready(d *home.Device) error
	Transmit(cmd *home.Command, d *home.Device) error
}

const transferFault = "IR transfer failed · check power and correct estimate"

type Controller struct {
	P         *Params
	States    map[int]*State
	Log       func(string)
	History   []float64
	Candidate *float64
	Targets   map[string]float64

	clock Clock
	tx    Transmitter
	last  float64
	txAt  float64
}

// New uses the default parameters.
func New(clock Clock, tx Transmitter, log func(string)) *Controller {
	p := DefaultParams()
	return NewWithParams(&p, clock, tx, log)
}

// NewWithParams shares p, which must already be validated and is never modified.
func NewWithParams(p *Params, clock Clock, tx Transmitter, log func(string)) *Controller {
	return &Controller{P: p, States: map[int]*State{}, Log: log, Targets: map[string]float64{},
		clock: clock, tx: tx, txAt: -1}
}

func delta(a []float64, n int) float64 {
	return (sum(pySlice(a, -3, len(a))) - sum(pySlice(a, -3-n, len(a)-n))) / 3
}

func sustained(a []float64, d float64) bool {
	if len(a) < 11 || d*delta(a, 8) < .15 {
		return false
	}
	n := len(a)
	for _, i := range []int{n - 3, n - 2, n - 1} {
		if d*(a[i]-a[i-8]) < .1 {
			return false
		}
	}
	return true
}

var defaultParams = DefaultParams()

// Comfort is the humidity-adjusted target with the default parameters.
func Comfort(target float64, h *float64, enabled bool) float64 {
	return defaultParams.comfort(target, h, enabled)
}

// State returns the device's state, resetting learning if its effect changed.
func (c *Controller) State(d *home.Device) *State {
	s, ok := c.States[d.ID]
	if !ok {
		s = newState(d.ThermalEffect)
		c.States[d.ID] = s
	}
	s.band = c.P.Band.RestartC
	if s.Effect != d.ThermalEffect {
		s.Effect = d.ThermalEffect
		s.Clear()
		s.ResetLearning()
		s.Speed = 0
	}
	return s
}

func (c *Controller) send(d *home.Device, cmd *home.Command) error {
	if wait := c.txAt + c.P.Timing.IRGapS - c.clock.Now(); wait > 0 {
		c.clock.Sleep(wait)
	}
	s := c.State(d)
	// Nothing has been sent if the board is missing or offline.
	if err := c.tx.Ready(d); err != nil {
		return err
	}
	err := c.tx.Transmit(cmd, d)
	c.txAt = c.clock.Now()
	if err != nil {
		// Delivery is ambiguous after a lost ACK. Especially for toggles, do
		// not send another automatic command until a human resolves it.
		s.Clear()
		s.Last = c.clock.Now()
		s.Known = false
		s.Fault = transferFault
		c.Log(d.Name + " · " + s.Fault)
		return errors.New(s.Fault + " (" + err.Error() + ")")
	}
	s.Label = cmd.Label
	if !s.On && (cmd.Role == home.RolePowerOn || (cmd.Role == home.RolePower && s.Known)) {
		s.Usage.Record(c.txAt, false, nil, true)
	}
	c.Log(d.Name + " · " + cmd.Label)
	return nil
}

// Manual sends a command chosen by a person and updates the estimate.
func (c *Controller) Manual(d *home.Device, r *home.Room, cmd *home.Command, t *float64, enabled bool) error {
	if err := c.send(d, cmd); err != nil {
		return err
	}
	s := c.State(d)
	role := cmd.Role
	s.Clear()
	if role == home.RoleSpeed {
		s.Speed = cmd.Level
		s.SpeedSince = c.txAt
	}
	if role == home.RolePower || role == home.RolePowerOn || role == home.RolePowerOff {
		uncertain := role == home.RolePower && !s.Known
		on := role == home.RolePowerOn
		if role == home.RolePower {
			on = !s.On
		}
		s.Power(on, t, c.txAt)
		if uncertain {
			s.Known = false
			s.On = false
			s.Fault = "Toggle sent · confirm actual power state"
		}
		s.Last = c.txAt
		if enabled && s.Known && !s.On && s.Effect == home.EffectCools && t != nil {
			s.watchOff(*t, r.TargetC)
		}
	}
	return nil
}

func (c *Controller) fire(d *home.Device, role string, level int, toggle bool) error {
	s := c.State(d)
	options := []string{role}
	if toggle && s.Known {
		options = append(options, home.RolePower)
	}
	for _, option := range options {
		for i := range d.Commands {
			if d.Commands[i].Role == option && d.Commands[i].Level == level {
				return c.send(d, &d.Commands[i])
			}
		}
	}
	return errors.New("Missing " + role + " or unknown toggle state")
}

func hasRole(d *home.Device, roles ...string) bool {
	for _, cmd := range d.Commands {
		for _, r := range roles {
			if cmd.Role == r {
				return true
			}
		}
	}
	return false
}

func findRoom(data *home.Data, id int) *home.Room {
	for i := range data.Rooms {
		if data.Rooms[i].ID == id {
			return &data.Rooms[i]
		}
	}
	panic(fmt.Sprintf("device references unknown room %d", id))
}

// Sample runs one decision pass with the latest reading.
func (c *Controller) Sample(data *home.Data, reading home.Reading, now float64) {
	gap := now-c.last > 45
	c.last = now
	var t *float64
	if reading.Valid {
		t = reading.TempC
	}
	if gap || t == nil {
		c.History = nil
		c.Candidate = nil
	}
	// A sudden jump must be confirmed by the next sample before it is used.
	if t != nil && len(c.History) > 0 && math.Abs(*t-c.History[len(c.History)-1]) > c.P.Band.JumpC &&
		(c.Candidate == nil || math.Abs(*t-*c.Candidate) > c.P.Band.JumpConfirmC) {
		c.Candidate = home.Ptr(*t)
		t = nil
	} else if t != nil {
		if c.Candidate != nil {
			c.History = nil
		}
		c.Candidate = nil
		c.History = appendLast(c.History, *t, 31)
	}
	var h *float64
	if t != nil {
		h = reading.HumidityPct
	}
	c.Targets = map[string]float64{}
	for _, r := range data.Rooms {
		c.Targets[strconv.Itoa(r.ID)] = c.P.comfort(r.TargetC, h, data.Comfort)
	}
	hv := 50.0
	if h != nil && *h >= 0 && *h <= 100 {
		hv = *h
	}
	devices := make([]*home.Device, len(data.Devices))
	for i := range data.Devices {
		devices[i] = &data.Devices[i]
		c.State(devices[i])
	}
	coordinate := data.Coordinate
	conflict := false
	if coordinate && t != nil {
		// Rooms on one sensor must not start opposing units.
		demands := map[string]bool{}
		for _, d := range devices {
			st := c.State(d)
			if st.Effect != home.EffectHeats && st.Effect != home.EffectCools {
				continue
			}
			room := findRoom(data, d.RoomID)
			diff := *t - c.Targets[strconv.Itoa(room.ID)]
			wanted := diff
			if st.Effect != home.EffectCools {
				wanted = -diff
			}
			if st.On || (d.Enabled && room.Enabled && wanted > c.P.Band.RestartC) {
				demands[st.Effect] = true
			}
		}
		conflict = len(demands) > 1
		sort.SliceStable(devices, func(i, j int) bool {
			return devices[i].ThermalEffect != home.EffectCirculates && devices[j].ThermalEffect == home.EffectCirculates
		})
	}
	for _, d := range devices {
		s := c.State(d)
		s.Reason = ""
		r := findRoom(data, d.RoomID)
		s.Adaptive = data.Adaptive
		s.Eco = data.Eco
		var outside *bool
		if t != nil {
			outside = home.Ptr(math.Abs(*t-r.TargetC) > c.P.Band.RestartC)
		}
		s.Usage.Record(now, s.On && s.Known, outside, false)
		active := data.Enabled && d.Enabled && r.Enabled && s.Effect != home.EffectNone
		if gap || !active || t == nil {
			s.Clear()
		}
		if !active || t == nil {
			continue
		}
		if s.Fault != "" {
			s.Status = "WARNING"
			continue
		}
		old := s.Status
		var err error
		target := c.Targets[strconv.Itoa(r.ID)]
		switch {
		case s.Effect == home.EffectCirculates:
			assist := 0
			if coordinate && !conflict {
				for _, unit := range devices {
					ac := c.State(unit)
					if unit.RoomID != d.RoomID || !unit.Enabled || ac.Effect != home.EffectCools || !ac.Known {
						continue
					}
					if ac.On && target < *t && *t <= target+1 {
						assist = max(assist, 2)
					} else if !ac.On && ac.Off != nil && now-ac.Since < c.P.Timing.FanAfterCoolingS && *t >= target-.25 {
						assist = max(assist, 1)
					}
				}
			}
			if s.Eco && *t <= target+c.P.Fan.EcoNearC && hv < c.P.Fan.HumidPct && assist == 0 {
				assist = -1
			}
			err = c.fan(d, s, *t, hv, now, assist)
		case conflict && !s.On:
			s.Clear()
			s.Reason = "Heating and cooling demands conflict"
		default:
			err = c.primary(d, s, *t, target, now)
		}
		if err != nil {
			s.Clear()
			s.Status = "WARNING"
			if s.Fault == "" {
				s.Reason = err.Error()
			}
			if old != s.Status {
				c.Log(d.Name + " · " + err.Error())
			}
		}
		if old != s.Status {
			c.Log(fmt.Sprintf("Device %d: %s", d.ID, s.Status))
		}
	}
}

func (c *Controller) fan(d *home.Device, s *State, t, h, now float64, assist int) error {
	n := c.P.tier(t, h)
	if s.On && n < s.Speed {
		n = min(s.Speed, c.P.tier(t+c.P.Fan.HoldC, h+c.P.Fan.HoldPct))
	}
	if assist < 0 {
		if n > 1 {
			n--
			s.Reason = "Eco · lower fan tier near target"
		}
	} else if assist != 0 {
		n = max(n, assist)
		if assist == 2 {
			s.Reason = "Assisting cooling"
		} else {
			s.Reason = "Circulating after cooling"
		}
	}
	var levels []int
	if n != 0 {
		for _, cmd := range d.Commands {
			if cmd.Role == home.RoleSpeed {
				levels = append(levels, cmd.Level)
			}
		}
		if len(levels) > 0 {
			best := levels[0]
			for _, l := range levels[1:] {
				dl, db := abs(l-n), abs(best-n)
				if dl < db || (dl == db && l < best) {
					best = l
				}
			}
			n = best
		} else {
			s.Reason = "Power only · no fan speeds assigned"
		}
	}
	if n != 0 && !s.On && !hasRole(d, home.RolePowerOff, home.RolePower) {
		return errors.New("Learn and tag an OFF command")
	}
	if (n != 0) != s.On {
		if now-s.Last < c.P.Timing.MinCycleS {
			return nil
		}
		role := home.RolePowerOff
		if n != 0 {
			role = home.RolePowerOn
		}
		if err := c.fire(d, role, 0, true); err != nil {
			return err
		}
		s.Power(n != 0, home.Ptr(t), c.txAt)
		s.Last = c.txAt
	}
	if n != 0 && len(levels) > 0 && n != s.Speed {
		if err := c.fire(d, home.RoleSpeed, n, false); err != nil {
			return err
		}
		s.Speed = n
		s.SpeedSince = c.txAt
		s.Status = "UNVERIFIED"
	}
	return nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (c *Controller) others(s *State, f func(o *State)) {
	// Python iterates states in insertion order; order does not affect these updates.
	for _, o := range c.States {
		if o != s {
			f(o)
		}
	}
}

func (c *Controller) primary(d *home.Device, s *State, t, target, now float64) error {
	direction := 1.0
	if s.Effect == home.EffectCools {
		direction = -1
	}
	errorC := direction * (target - t)
	alone := true
	c.others(s, func(o *State) {
		if o.Effect == home.EffectCirculates {
			return
		}
		if o.On {
			alone = false
		}
		if s.On {
			o.Learn, o.Check = false, false
			o.Tail = nil
			o.RestStart = nil
		}
	})
	sTarget := target
	if s.hasTarget {
		sTarget = s.target
	}
	if !alone || sTarget != target {
		s.RestStart = nil
		s.Forecast = nil
		s.Tail = nil
		s.Learn = false
		if s.Check {
			s.Clear()
		}
	}
	if len(s.Tail) > 0 {
		s.Tail = append(s.Tail, t)
		if len(s.Tail) == 7 {
			coast := direction * (sum(s.Tail[4:])/3 - s.Tail[0])
			retreat := coast < -.6
			for _, v := range s.Tail[1:] {
				if direction*(v-s.Tail[0]) >= 0 {
					retreat = false
				}
			}
			if (-.6 <= coast && coast <= .6) || retreat {
				w := 1.0
				if s.Cycles != 0 {
					w = .35
				}
				s.Rate += w * (s.cycleRate - s.Rate)
				s.Coast += w * (math.Min(.25, math.Max(0, coast)) - s.Coast)
				if direction*(t-target) < -.05 {
					s.Coast *= .5
				}
				s.RunS += w * (math.Min(86400, s.cycleS) - s.RunS)
				s.RestStart = home.Ptr(t)
				s.Cycles++
				c.Log(fmt.Sprintf("%s · learned cycle %d", d.Name, s.Cycles))
			}
			s.Tail = nil
		}
	}
	if !s.On {
		if errorC <= s.restartBand() {
			if s.Check {
				return c.verifyOff(d, s, t, now)
			}
			return nil
		}
		if s.Check {
			s.Check = false
			s.Status = "OFF"
			s.Trend = nil
		}
		if now-s.Last < c.P.Timing.MinCycleS {
			return nil
		}
		// An automatic start must have a way to stop.
		if !hasRole(d, home.RolePower, home.RolePowerOff) {
			return errors.New("Learn and tag an OFF command")
		}
		if err := c.fire(d, home.RolePowerOn, 0, true); err != nil {
			return err
		}
		if s.RestStart != nil && 300 <= now-s.Since && now-s.Since <= 86400 {
			elapsed := now - s.Since
			rebound := direction * (*s.RestStart - t) * 3600 / (elapsed - 180)
			w := 1.0
			if s.RestS != 0 {
				w = .35
			}
			s.RestS += w * (elapsed - s.RestS)
			s.Rebound += w * (math.Min(60, math.Max(0, rebound)) - s.Rebound)
		}
		s.Power(true, home.Ptr(t), c.txAt)
		s.Last = c.txAt
		s.Learn = alone
		s.target, s.hasTarget = target, true
		c.others(s, func(o *State) {
			o.Learn, o.Check = false, false
			o.Tail = nil
			o.RestStart = nil
		})
	}
	previous := s.Forecast
	s.Forecast = nil
	if errorC > 0 {
		if !alone {
			s.Trend = nil
			s.ETA = 0
			s.Status = "UNVERIFIED"
			s.Reason = "Multiple units active · response is ambiguous"
			return nil
		}
		rate, err := c.verify(d, s, t, direction, errorC)
		if err != nil {
			return err
		}
		if alone && s.Learn && (s.Status == "STARTING" || s.Status == "WORKING") {
			coast := 0.0
			if s.Cycles >= 2 {
				coast = s.Coast
			}
			s.Forecast = forecastFit(s.Trend, direction, errorC, coast)
			if s.Forecast != nil && (previous == nil || previous.Stop != s.Forecast.Stop) {
				action := "continue"
				if s.Forecast.Stop {
					action = "stop"
				}
				c.Log(d.Name + " · forecast would " + action)
			}
		}
		if s.Adaptive && s.Forecast != nil {
			rate = s.Forecast.Rate
		}
		// Use the full learned residual only if both estimates agree and the
		// projected movement stays within one minute.
		margin := math.Min(s.Coast-.05, rate/30)
		if s.Eco && s.Adaptive && s.Forecast != nil && s.Forecast.Minutes <= 1 {
			margin = math.Max(margin, math.Min(s.Coast, rate/60))
		}
		if !(s.Learn && s.Cycles >= 2 && s.Coast >= .1 && s.Status == "WORKING" && errorC <= margin) {
			return nil
		}
	}
	if now-s.Last < c.P.Timing.MinCycleS {
		s.ETA = 0
		if errorC <= 0 {
			// A fast unit can cross target before its minimum run ends.
			// Keep observing while the guard delays the OFF command.
			s.Trend = appendLast(s.Trend, t, 31)
			s.Status = "AT_TARGET"
		}
		return nil
	}
	hours := (now - s.Since) / 3600
	progress := 0.0
	if s.Start != nil {
		progress = direction * (t - *s.Start)
	}
	learn := s.Learn && hours >= 5.0/60 && .3 <= progress && progress <= 60*hours && direction*s.slope() > 0
	if err := c.fire(d, home.RolePowerOff, 0, true); err != nil {
		return err
	}
	s.Power(false, home.Ptr(t), c.txAt)
	s.Last = c.txAt
	s.Early = errorC > 0
	if s.Early {
		c.Log(d.Name + " · stopped early for learned residual movement")
	}
	if direction < 0 && alone {
		s.watchOff(t, target)
	}
	if learn {
		s.cycleS = hours * 3600
		s.cycleRate = progress / hours
		s.Tail = []float64{t}
	}
	return nil
}

func (c *Controller) verify(d *home.Device, s *State, t, direction, errorC float64) (float64, error) {
	s.Trend = appendLast(s.Trend, t, 31)
	a := s.Trend
	n := len(a)
	if n < 11 {
		if s.Retry != 0 {
			s.Status = "RETRYING"
		} else {
			s.Status = "STARTING"
		}
		return 0, nil
	}
	progress := direction * delta(a, n-3)
	recent := direction * delta(a, 8)
	rate := direction * s.slope()
	if math.Min(rate, recent*15) >= .75 {
		rate = (rate + recent*15) / 2
	} else {
		rate = 0
	}
	if rate != 0 && s.Cycles >= 2 {
		rate = .75*rate + .25*s.Rate
	}
	s.ETA = 0
	if rate != 0 {
		s.ETA = 60 * errorC / rate
	}
	threshold := .3
	if s.Cycles >= 2 {
		threshold = math.Min(.3, math.Max(.15, s.Rate*7/60))
	}
	switch {
	case n == 31 && progress+.00001 < threshold:
		if errorC <= .5 || recent >= .15 {
			s.Status = "MONITORING"
		} else if s.Retry != 0 || s.Status == "WARNING" || !hasRole(d, home.RolePowerOn) {
			s.Status = "WARNING"
		} else {
			s.Retry = 1
			if err := c.fire(d, home.RolePowerOn, 0, false); err != nil {
				return 0, err
			}
			s.Learn = false
			s.Last = c.txAt
			s.Trend = nil
			s.ETA = 0
			s.Status = "RETRYING"
		}
	case sustained(a, -direction):
		s.Status = "OPPOSITE"
	case progress+.00001 >= threshold:
		s.Status = "WORKING"
	case n >= 21 && progress < threshold*2/3:
		s.Status = "SUSPECT"
	case progress >= .1:
		s.Status = "IMPROVING"
	default:
		s.Status = "NO_RESPONSE"
	}
	switch s.Status {
	case "WARNING", "SUSPECT", "NO_RESPONSE":
		s.Reason = "Weak response · check appliance"
	case "OPPOSITE":
		s.Reason = "Temperature moving away from target"
	}
	return rate, nil
}

func (c *Controller) verifyOff(d *home.Device, s *State, t, now float64) error {
	s.Trend = appendLast(s.Trend, t, 31)
	a := s.Trend
	if now-s.Last < c.P.Timing.OffVerifyS || len(a) < 21 {
		if s.OffRetry == 0 && now-s.Last >= c.P.Timing.MinCycleS {
			s.Status = "OFF_CHECKING"
		}
		return nil
	}
	// The prior coast may be revised by the current verification.
	residual := .25
	if s.prior.Cycles >= 2 {
		residual = s.prior.Coast
	}
	limit := math.Min(s.target-.3, *s.Off-residual-.1)
	s.Check = false
	s.Status = "OFF"
	tail := a[len(a)-3:]
	if sustained(a, -1) && math.Max(tail[0], math.Max(tail[1], tail[2])) <= limit && delta(a, 4) <= -.05 {
		s.Learned = s.prior
		s.RestStart = nil
		if s.OffRetry != 0 || !hasRole(d, home.RolePowerOff) {
			s.Status = "OFF_WARNING"
			return nil
		}
		if err := c.fire(d, home.RolePowerOff, 0, false); err != nil {
			return err
		}
		s.OffRetry = 1
		s.Check = true
		s.Last = c.txAt
		s.Trend = []float64{t}
		s.Status = "OFF_RETRYING"
	}
	return nil
}
