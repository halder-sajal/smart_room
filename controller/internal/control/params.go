package control

import (
	"errors"
	"fmt"
	"math"
)

// Params are the tunable thresholds of the control loop. The defaults are the
// reference values: with them, the golden runs must replay bit-exactly.
//
// The 30 s sample interval is not a parameter: trend and history windows are
// counted in samples (11 for a trend, 31 for history), so changing the
// interval would silently change how much history every decision sees.
type Params struct {
	Timing  Timing          `yaml:"timing" json:"timing"`
	Band    Band            `yaml:"band" json:"band"`
	Comfort ComfortSettings `yaml:"comfort" json:"comfort"`
	Fan     FanSettings     `yaml:"fan" json:"fan"`
}

type Timing struct {
	// Minimum time between power commands to one unit (compressor protection).
	MinCycleS float64 `yaml:"min_cycle_s" json:"min_cycle_s"`
	// After an AC stops, how long its room fan keeps circulating.
	FanAfterCoolingS float64 `yaml:"fan_after_cooling_s" json:"fan_after_cooling_s"`
	// How long after OFF the controller watches for a missed OFF command.
	OffVerifyS float64 `yaml:"off_verify_s" json:"off_verify_s"`
	// Gap between two IR sends from one controller.
	IRGapS float64 `yaml:"ir_gap_s" json:"ir_gap_s"`
}

type Band struct {
	// A stopped unit restarts when the room is this far past the target.
	RestartC float64 `yaml:"restart_c" json:"restart_c"`
	// A reading that jumps more than this is held until the next one confirms it.
	JumpC float64 `yaml:"jump_c" json:"jump_c"`
	// The confirming reading must be within this of the held one.
	JumpConfirmC float64 `yaml:"jump_confirm_c" json:"jump_confirm_c"`
	// Allowed room targets.
	TargetMinC float64 `yaml:"target_min_c" json:"target_min_c"`
	TargetMaxC float64 `yaml:"target_max_c" json:"target_max_c"`
}

// Comfort shifts the target by humidity when the comfort option is on.
type ComfortSettings struct {
	HumidPct     float64 `yaml:"humid_pct" json:"humid_pct"`
	HumidOffsetC float64 `yaml:"humid_offset_c" json:"humid_offset_c"`
	MuggyPct     float64 `yaml:"muggy_pct" json:"muggy_pct"`
	MuggyOffsetC float64 `yaml:"muggy_offset_c" json:"muggy_offset_c"`
	DryPct       float64 `yaml:"dry_pct" json:"dry_pct"`
	DryOffsetC   float64 `yaml:"dry_offset_c" json:"dry_offset_c"`
}

// Fan is the circulating-fan ladder: speed 1/2/3 from these temperatures,
// one step faster at high humidity.
type FanSettings struct {
	SpeedC   [3]float64 `yaml:"speed_c,flow" json:"speed_c"`
	HumidPct float64    `yaml:"humid_pct" json:"humid_pct"`
	HoldC    float64    `yaml:"hold_c" json:"hold_c"`         // hysteresis before slowing down
	HoldPct  float64    `yaml:"hold_pct" json:"hold_pct"`     // humidity hysteresis
	EcoNearC float64    `yaml:"eco_near_c" json:"eco_near_c"` // eco: one tier lower this close to target
}

func DefaultParams() Params {
	return Params{
		Timing:  Timing{MinCycleS: 300, FanAfterCoolingS: 300, OffVerifyS: 600, IRGapS: .5},
		Band:    Band{RestartC: .75, JumpC: .8, JumpConfirmC: .3, TargetMinC: 10, TargetMaxC: 32},
		Comfort: ComfortSettings{HumidPct: 75, HumidOffsetC: -.5, MuggyPct: 65, MuggyOffsetC: -.25, DryPct: 35, DryOffsetC: .25},
		Fan:     FanSettings{SpeedC: [3]float64{24, 26, 28}, HumidPct: 70, HoldC: .2, HoldPct: 2, EcoNearC: .25},
	}
}

type rangeCheck struct {
	name     string
	v        float64
	min, max float64
	why      string
}

// Validate rejects values that would harm an appliance or break the algorithm.
func (p Params) Validate() error {
	checks := []rangeCheck{
		{"timing.min_cycle_s", p.Timing.MinCycleS, 180, 3600, "below 180 s compressors short-cycle"},
		{"timing.fan_after_cooling_s", p.Timing.FanAfterCoolingS, 0, 3600, ""},
		{"timing.off_verify_s", p.Timing.OffVerifyS, p.Timing.MinCycleS, 3600, "must be at least min_cycle_s"},
		{"timing.ir_gap_s", p.Timing.IRGapS, .2, 5, "boards need time between frames"},
		{"band.restart_c", p.Band.RestartC, .2, 3, ""},
		{"band.jump_c", p.Band.JumpC, .3, 5, ""},
		{"band.jump_confirm_c", p.Band.JumpConfirmC, .05, p.Band.JumpC, "must not exceed jump_c"},
		{"band.target_min_c", p.Band.TargetMinC, 5, p.Band.TargetMaxC - 1, ""},
		{"band.target_max_c", p.Band.TargetMaxC, p.Band.TargetMinC + 1, 40, ""},
		{"comfort.humid_pct", p.Comfort.HumidPct, p.Comfort.MuggyPct, 100, "must be at least muggy_pct"},
		{"comfort.muggy_pct", p.Comfort.MuggyPct, p.Comfort.DryPct, p.Comfort.HumidPct, "must lie between dry_pct and humid_pct"},
		{"comfort.dry_pct", p.Comfort.DryPct, 0, p.Comfort.MuggyPct, ""},
		{"comfort.humid_offset_c", p.Comfort.HumidOffsetC, -2, 2, ""},
		{"comfort.muggy_offset_c", p.Comfort.MuggyOffsetC, -2, 2, ""},
		{"comfort.dry_offset_c", p.Comfort.DryOffsetC, -2, 2, ""},
		{"fan.humid_pct", p.Fan.HumidPct, 0, 100, ""},
		{"fan.hold_c", p.Fan.HoldC, 0, 2, ""},
		{"fan.hold_pct", p.Fan.HoldPct, 0, 20, ""},
		{"fan.eco_near_c", p.Fan.EcoNearC, 0, 3, ""},
	}
	var errs []error
	for _, c := range checks {
		if math.IsNaN(c.v) || c.v < c.min || c.v > c.max {
			msg := fmt.Sprintf("%s = %g: allowed %g to %g", c.name, c.v, c.min, c.max)
			if c.why != "" {
				msg += " (" + c.why + ")"
			}
			errs = append(errs, errors.New(msg))
		}
	}
	s := p.Fan.SpeedC
	if !(s[0] < s[1] && s[1] < s[2]) || s[0] < 10 || s[2] > 40 {
		errs = append(errs, fmt.Errorf("fan.speed_c = %v: must rise, within 10 to 40 °C", s))
	}
	return errors.Join(errs...)
}

// comfort adjusts the target by humidity in discrete steps, so the target does
// not change continuously during learning.
func (p *Params) comfort(target float64, h *float64, enabled bool) float64 {
	if !enabled || h == nil || *h < 0 || *h > 100 {
		return target
	}
	c := p.Comfort
	offset := 0.0
	switch {
	case *h >= c.HumidPct:
		offset = c.HumidOffsetC
	case *h >= c.MuggyPct:
		offset = c.MuggyOffsetC
	case *h < c.DryPct:
		offset = c.DryOffsetC
	}
	return math.Min(p.Band.TargetMaxC, math.Max(p.Band.TargetMinC, target+offset))
}

// tier is the fan comfort ladder, bumped by one step at high humidity.
func (p *Params) tier(t, h float64) int {
	s := p.Fan.SpeedC
	n := boolInt(t >= s[0]) + boolInt(t >= s[1]) + boolInt(t >= s[2])
	if n > 0 && n < 3 && h >= p.Fan.HumidPct {
		return n + 1
	}
	return n
}

// ClampTarget keeps a room target in the allowed range.
func (p *Params) ClampTarget(t float64) float64 {
	return math.Min(p.Band.TargetMaxC, math.Max(p.Band.TargetMinC, t))
}
