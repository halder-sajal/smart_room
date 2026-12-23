package control

import (
	"strings"
	"testing"

	"miniclimate/internal/home"
)

func TestDefaultParamsAreValid(t *testing.T) {
	if err := DefaultParams().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]func(p *Params){
		"timing.min_cycle_s":  func(p *Params) { p.Timing.MinCycleS = 60 },
		"timing.off_verify_s": func(p *Params) { p.Timing.OffVerifyS = 200 },
		"timing.ir_gap_s":     func(p *Params) { p.Timing.IRGapS = 0 },
		"band.jump_confirm_c": func(p *Params) { p.Band.JumpConfirmC = 2 },
		"band.target_max_c":   func(p *Params) { p.Band.TargetMaxC = 9 },
		"comfort.muggy_pct":   func(p *Params) { p.Comfort.MuggyPct = 90 },
		"fan.speed_c":         func(p *Params) { p.Fan.SpeedC = [3]float64{28, 26, 24} },
	}
	for want, mutate := range cases {
		p := DefaultParams()
		mutate(&p)
		err := p.Validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// Every problem is reported at once.
	p := DefaultParams()
	p.Timing.MinCycleS, p.Fan.HoldC = 10, -1
	if err := p.Validate(); strings.Count(err.Error(), "\n") < 1 {
		t.Fatalf("want all errors, got %v", err)
	}
}

// paramHarness runs primary() with custom parameters.
func paramHarness(t *testing.T, mutate func(p *Params)) *harness {
	h := newHarness(t)
	p := DefaultParams()
	mutate(&p)
	h.c = NewWithParams(&p, h.clock, h, func(string) {})
	h.s = h.c.State(h.d)
	return h
}

func TestMinCycleIsHonoured(t *testing.T) {
	for _, minCycle := range []float64{300, 900} {
		h := paramHarness(t, func(p *Params) { p.Timing.MinCycleS = minCycle })
		h.tick(29, 25) // start
		if len(h.sent) != 1 {
			t.Fatalf("start: %v", h.sent)
		}
		var off float64
		for i := 0; i < 60 && off == 0; i++ {
			h.tick(24, 25) // well past target: stop as soon as allowed
			if len(h.sent) == 2 {
				off = h.sent[1].at - h.sent[0].at
			}
		}
		if off < minCycle || off > minCycle+30 {
			t.Fatalf("min_cycle_s %v: stopped after %v s", minCycle, off)
		}
	}
}

func TestRestartBandIsHonoured(t *testing.T) {
	h := paramHarness(t, func(p *Params) { p.Band.RestartC = 1.5 })
	h.tick(26.2) // 1.2 past a 25 °C target: inside the wider band
	if len(h.sent) != 0 {
		t.Fatal("started inside the configured band")
	}
	h.tick(26.6)
	if len(h.sent) != 1 {
		t.Fatal("did not start outside the band")
	}
}

func TestComfortAndFanParams(t *testing.T) {
	p := DefaultParams()
	p.Comfort.HumidPct, p.Comfort.HumidOffsetC = 80, -1
	if got := p.comfort(25, home.Ptr(85.0), true); got != 24 {
		t.Fatalf("comfort %v", got)
	}
	if got := p.comfort(25, home.Ptr(76.0), true); got != 24.75 { // now the muggy step
		t.Fatalf("comfort %v", got)
	}
	p.Fan.SpeedC = [3]float64{20, 22, 24}
	if n := p.tier(21, 50); n != 1 {
		t.Fatalf("tier %d", n)
	}
	if p.ClampTarget(50) != p.Band.TargetMaxC || p.ClampTarget(0) != p.Band.TargetMinC {
		t.Fatal("clamp")
	}
}
