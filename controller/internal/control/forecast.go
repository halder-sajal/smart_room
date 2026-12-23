package control

import "math"

// Forecast is a projected time to target from a fit of recent samples.
type Forecast struct {
	Minutes float64 `json:"minutes"`
	Rate    float64 `json:"rate"`
	Stop    bool    `json:"stop"`
}

// forecastFit fits up to five minutes of uninterrupted 30-second measurements.
// It returns nil when the trend is too weak, too noisy or curving.
func forecastFit(values []float64, direction, errorC, coast float64) *Forecast {
	if len(values) < 5 || errorC <= 0 {
		return nil
	}
	a := pySlice(values, -11, len(values))
	n := float64(len(a))
	centre := (n - 1) / 2
	mean := sum(a) / n
	xx := n * (n*n - 1) / 12
	terms := make([]float64, len(a))
	for i, v := range a {
		terms[i] = (float64(i) - centre) * (v - mean)
	}
	change := sum(terms) / xx
	// A short window is useful only when rapid change dominates noise.
	min := .75 / 120
	if len(a) < 11 {
		min = .1
	}
	if change*direction < min || math.Abs(change) > .5 {
		return nil
	}
	for i, v := range a {
		r := v - mean - (float64(i)-centre)*change
		terms[i] = r * r
	}
	residual := sum(terms)
	explained := xx * change * change
	if residual > explained*.25 || math.Abs(a[len(a)-1]-mean-centre*change) > .12 {
		return nil
	}
	eta := errorC / (2 * math.Abs(change))
	return &Forecast{
		Minutes: pyRound(eta, 1),
		Rate:    pyRound(math.Abs(change)*120, 2),
		Stop:    len(a) == 11 && coast >= .1 && errorC <= math.Min(coast-.05, 4*math.Abs(change)),
	}
}
