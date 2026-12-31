package analyze

import "math"

// z95 is how many standard deviations either side of the middle of a normal
// distribution hold 95% of it.
const z95 = 1.959963984540054

// missChance is the chance of missing a flaky test that DetectableRate and
// RunsNeeded accept: 5%, so a flaky test is caught with 95% probability.
const missChance = 0.05

// Interval is a range of rates, from 0 to 1.
type Interval struct {
	Low, High float64
}

// Wilson returns the 95% Wilson score interval for a test that failed in failed
// of its ran runs: the range of real failure rates that fit that result.
//
// The simpler formula, rate ± z·√(rate·(1-rate)/n), goes wrong with few runs. For
// 0 failures in 20 it gives exactly 0% to 0%, as if 20 runs could prove that a
// test never fails. Wilson gives 0% to 16%.
func Wilson(failed, ran int) Interval {
	if ran == 0 {
		return Interval{0, 1} // no runs say nothing
	}
	n := float64(ran)
	rate := float64(failed) / n
	z2 := z95 * z95

	scale := 1 + z2/n
	middle := (rate + z2/(2*n)) / scale
	half := z95 / scale * math.Sqrt(rate*(1-rate)/n+z2/(4*n*n))

	interval := Interval{Low: middle - half, High: middle + half}
	// These ends are exact. Computing them leaves a tiny rounding error.
	if failed == 0 {
		interval.Low = 0
	}
	if failed == ran {
		interval.High = 1
	}
	return interval
}

// DetectableRate says what a clean result means. If a test passed all of its
// runs, any real failure rate above the returned one would have shown at least
// one failure with 95% probability.
//
// A test with failure rate p passes n independent runs with probability
// (1-p)^n. This solves (1-p)^n = 5% for p.
func DetectableRate(runs int) float64 {
	if runs == 0 {
		return 1
	}
	return 1 - math.Pow(missChance, 1/float64(runs))
}

// RunsNeeded returns how many runs give a 95% chance of seeing at least one
// failure of a test with the given failure rate, which must be between 0 and 1.
func RunsNeeded(rate float64) int {
	return int(math.Ceil(math.Log(missChance) / math.Log(1-rate)))
}
