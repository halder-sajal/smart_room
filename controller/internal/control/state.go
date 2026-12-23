package control

import (
	"math"

	"miniclimate/internal/home"
)

// Learned values. Order matters: it is the persisted row order and the
// order of State.prior (cycles, rate, coast, run_s, rest_s, rebound).
type Learned struct {
	Cycles  int
	Rate    float64 // typical progress while ON, °C/h
	Coast   float64 // residual movement after a stop, °C
	RunS    float64 // typical ON duration
	RestS   float64 // typical OFF duration
	Rebound float64 // drift back while OFF, °C/h
}

// State is the controller's estimate for one device. IR is one-way, so
// on/off is an assumption verified only by temperature movement.
type State struct {
	band   float64 // restart band from the controller's parameters
	Effect string
	Last   float64 // time of the last power change, gates the 5 min minimum cycle
	Usage  Usage
	Reason string
	Label  string
	Learned

	Fault      string
	Known      bool
	On         bool
	Since      float64
	Start      *float64 // temperature when switched on
	Off        *float64 // temperature when switched off (cooling OFF check)
	Early      bool
	Speed      int
	Retry      int
	OffRetry   int
	SpeedSince float64

	Trend     []float64
	Tail      []float64
	Learn     bool
	Check     bool
	RestStart *float64
	Forecast  *Forecast
	ETA       float64
	Status    string

	Adaptive, Eco bool

	target    float64
	hasTarget bool
	prior     Learned
	cycleS    float64
	cycleRate float64
}

func newState(effect string) *State {
	s := &State{Effect: effect, Last: -1000}
	s.Learned = Learned{}
	s.Power(false, nil, 0)
	s.Known = false
	return s
}

// Clear drops transient observations.
func (s *State) Clear() {
	s.Trend = nil
	s.Tail = nil
	s.Learn = false
	s.Check = false
	s.RestStart = nil
	s.Forecast = nil
	s.Reason = ""
	s.ETA = 0
	if s.On {
		s.Status = "UNVERIFIED"
	} else {
		s.Status = "OFF"
	}
}

// ResetLearning forgets learned cycle summaries.
func (s *State) ResetLearning() { s.Learned = Learned{} }

// Power records a (believed) power change at time now with temperature t.
func (s *State) Power(on bool, t *float64, now float64) {
	if s.Usage.started {
		s.Usage.Record(now, s.On && s.Known, nil, false)
	}
	s.Fault = ""
	s.Known = true
	s.On = on
	s.Since = now
	if on {
		s.Start = t
	} else {
		s.Start = nil
	}
	s.Off = nil
	s.Early = false
	s.Speed, s.Retry, s.OffRetry = 0, 0, 0
	s.SpeedSince = now
	s.Clear()
}

func (s *State) restartBand() float64 {
	band := s.band
	if band == 0 {
		band = .75 // a state used outside a Controller
	}
	if !s.Adaptive || s.Cycles < 2 || s.RestS == 0 {
		return band
	}
	// Anticipate up to one tick of fast rebound, never widen the band.
	// For short cycles, Eco defers that optional pre-start to the normal limit.
	if s.Eco && (s.RunS < 600 || s.RestS < 600) {
		return band
	}
	return band - math.Min(.1, s.Rebound/120)
}

func (s *State) slope() float64 {
	n := len(s.Trend) - 3
	if n >= 3 {
		return delta(s.Trend, n) * 120 / float64(n)
	}
	return 0
}

func (s *State) watchOff(t, target float64) {
	s.Check = true
	s.target, s.hasTarget = target, true
	s.Off = home.Ptr(t)
	s.prior = s.Learned
	s.Trend = []float64{t}
	s.Status = "OFF_SETTLING"
}

// View is the status shown by the API for one device.
type View struct {
	DeviceID       int       `json:"device_id"`
	Name           string    `json:"name"`
	RoomID         int       `json:"room_id"`
	Reason         string    `json:"reason"`
	IRError        bool      `json:"ir_error"`
	Enabled        bool      `json:"enabled"`
	ThermalEffect  string    `json:"thermal_effect"`
	Tracked        bool      `json:"tracked"`
	Usage          Totals    `json:"usage"`
	PreviousUsage  *Totals   `json:"previous_usage"`
	Forecast       *Forecast `json:"forecast"`
	MeanOnS        int       `json:"mean_on_s"`
	MeanOffS       int       `json:"mean_off_s"`
	ReboundCH      float64   `json:"rebound_c_h"`
	RestartC       float64   `json:"restart_c"`
	AssumedOn      bool      `json:"assumed_on"`
	DurationS      int       `json:"duration_s"`
	Verification   string    `json:"verification"`
	GuardS         int       `json:"guard_s"`
	StartC         *float64  `json:"start_c"`
	OffTempC       *float64  `json:"off_temp_c"`
	Speed          int       `json:"speed"`
	SpeedDurationS int       `json:"speed_duration_s"`
	LastCommand    string    `json:"last_command"`
	OffCheckS      int       `json:"off_check_s"`
	Retries        int       `json:"retries"`
	OffRetries     int       `json:"off_retries"`
	Cycles         int       `json:"cycles"`
	CoastC         float64   `json:"coast_c"`
	TypicalCH      float64   `json:"typical_c_h"`
	ETAMin         float64   `json:"eta_min"`
	EarlyStop      bool      `json:"early_stop"`
	Observing      bool      `json:"observing"`
	DeltaC         *float64  `json:"delta_c"`
	RateCH         float64   `json:"rate_c_h"`
}

func (s *State) View(d *home.Device, now float64) View {
	reason := s.Reason
	if s.Fault != "" {
		reason = s.Fault
	}
	offCheck := 0
	if s.Check {
		offCheck = max(0, pyInt(600-now+s.Last))
	}
	var deltaC *float64
	if len(s.Trend) >= 6 {
		deltaC = home.Ptr(delta(s.Trend, len(s.Trend)-3))
	}
	return View{
		DeviceID: d.ID, Name: d.Name, RoomID: d.RoomID, Reason: reason, IRError: s.Fault != "",
		Enabled: d.Enabled, ThermalEffect: s.Effect, Tracked: s.Known,
		Usage: s.Usage.Totals(), PreviousUsage: s.Usage.Previous, Forecast: s.Forecast,
		MeanOnS: pyInt(s.RunS), MeanOffS: pyInt(s.RestS), ReboundCH: s.Rebound, RestartC: s.restartBand(),
		AssumedOn: s.On, DurationS: pyInt(now - s.Since), Verification: s.Status,
		GuardS: max(0, pyInt(300-now+s.Last)), StartC: s.Start, OffTempC: s.Off,
		Speed: s.Speed, SpeedDurationS: pyInt(now - s.SpeedSince), LastCommand: s.Label,
		OffCheckS: offCheck, Retries: s.Retry, OffRetries: s.OffRetry, Cycles: s.Cycles,
		CoastC: s.Coast, TypicalCH: s.Rate, ETAMin: pyRound(s.ETA, 0), EarlyStop: s.Early,
		Observing: len(s.Tail) > 0, DeltaC: deltaC, RateCH: s.slope(),
	}
}
