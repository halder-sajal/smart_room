package control

import (
	"math"
	"strconv"
)

// Helpers that reproduce the Python reference's list and rounding semantics
// exactly, so the Go loop makes the same decisions on the same samples.

// pySlice returns a[i:j] with Python's negative-index and clamping rules.
func pySlice(a []float64, i, j int) []float64 {
	n := len(a)
	norm := func(k int) int {
		if k < 0 {
			k += n
			if k < 0 {
				k = 0
			}
		}
		if k > n {
			k = n
		}
		return k
	}
	i, j = norm(i), norm(j)
	if j < i {
		return nil
	}
	return a[i:j]
}

// sum matches CPython 3.12+ sum() over floats: Neumaier compensated
// summation (cs_add / cs_to_double in Python/bltinmodule.c), seeded with the
// first element because sum() starts from the integer 0.
func sum(a []float64) float64 {
	if len(a) == 0 {
		return 0
	}
	hi, lo := 0+a[0], 0.0
	for _, x := range a[1:] {
		t := hi + x
		if math.Abs(hi) >= math.Abs(x) {
			lo += (hi - t) + x
		} else {
			lo += (x - t) + hi
		}
		hi = t
	}
	if lo != 0 && !math.IsInf(lo, 0) && !math.IsNaN(lo) {
		return hi + lo
	}
	return hi
}

// last returns the final max elements of a, appending v first (Python: (a+[v])[-max:]).
func appendLast(a []float64, v float64, max int) []float64 {
	out := append(append([]float64(nil), a...), v)
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

// pyRound matches Python's round(x, nd): correctly rounded, ties to even on the exact binary value.
func pyRound(x float64, nd int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', nd, 64), 64)
	return v
}

// pyInt matches Python's int(x) for floats: truncation toward zero.
func pyInt(x float64) int { return int(x) }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
