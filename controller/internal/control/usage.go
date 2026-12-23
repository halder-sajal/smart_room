package control

import "math"

const day = 86400

// Totals for one 24-hour window.
type Totals struct {
	RuntimeS  int `json:"runtime_s"`
	Starts    int `json:"starts"`
	OutsideS  int `json:"outside_s"`
	ObservedS int `json:"observed_s"`
}

// Usage keeps two bounded, consecutive 24 h windows measured from the first observation.
// Estimated runtime counts through sampling gaps; room comfort is never inferred through one.
type Usage struct {
	started  bool
	Start    float64
	Last     float64
	Previous *Totals
	Runtime  float64
	Starts   int
	Outside  float64
	Observed float64
}

func (u *Usage) reset() { u.Runtime, u.Starts, u.Outside, u.Observed = 0, 0, 0, 0 }

func (u *Usage) Totals() Totals {
	return Totals{RuntimeS: pyInt(u.Runtime), Starts: u.Starts, OutsideS: pyInt(u.Outside), ObservedS: pyInt(u.Observed)}
}

// Record accounts the time since the last call. outside is nil when comfort is unknown.
func (u *Usage) Record(now float64, on bool, outside *bool, start bool) {
	if !u.started {
		u.started = true
		u.Start, u.Last = now, now
	}
	if now < u.Last {
		return
	}
	if now-u.Last > 45 {
		outside = nil
	}
	if now-u.Start >= day {
		end := u.Start + day
		if on {
			u.Runtime += end - u.Last
		}
		if outside != nil {
			u.Observed += end - u.Last
			if *outside {
				u.Outside += end - u.Last
			}
		}
		if now-end < day {
			t := u.Totals()
			u.Previous = &t
		} else {
			u.Previous = nil
		}
		u.Start += math.Floor((now-u.Start)/day) * day
		u.Last = u.Start
		u.reset()
	}
	dt := now - u.Last
	if on {
		u.Runtime += dt
	}
	if start {
		u.Starts++
	}
	if outside != nil && dt <= 45 {
		u.Observed += dt
		if *outside {
			u.Outside += dt
		}
	}
	u.Last = now
}
