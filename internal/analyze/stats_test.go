package analyze

import (
	"math"
	"testing"
)

func TestWilson(t *testing.T) {
	tests := []struct {
		failed, ran int
		low, high   float64
	}{
		// Published values: Newcombe, "Two-sided confidence intervals for the
		// single proportion", Statistics in Medicine 17 (1998), table I,
		// method 3. Given there to four decimals.
		{81, 263, 0.2553, 0.3662},
		{15, 148, 0.0624, 0.1605},
		{0, 20, 0, 0.1611},
		{1, 29, 0.0061, 0.1718},

		// Calculated with SciPy, binomtest(k, n).proportion_ci(method="wilson"),
		// and with statsmodels, which gives the same.
		{5, 20, 0.111862, 0.468701},
		{10, 20, 0.299298, 0.700702},
		{20, 20, 0.838875, 1},
		{1, 1, 0.206549, 1},
		{1, 300, 0.000589, 0.018637},

		{0, 0, 0, 1},
	}
	for _, tt := range tests {
		got := Wilson(tt.failed, tt.ran)
		if math.Abs(got.Low-tt.low) > 0.00006 || math.Abs(got.High-tt.high) > 0.00006 {
			t.Errorf("Wilson(%d, %d) = %.6f to %.6f, want %.6f to %.6f",
				tt.failed, tt.ran, got.Low, got.High, tt.low, tt.high)
		}
	}
}

// By definition, each end of the interval is a rate p for which the observed
// rate is exactly z standard errors away, where the standard error is that of p.
// This checks the formula without using it.
func TestWilsonMatchesItsDefinition(t *testing.T) {
	for ran := 1; ran <= 60; ran++ {
		for failed := 0; failed <= ran; failed++ {
			rate := float64(failed) / float64(ran)
			got := Wilson(failed, ran)
			if got.Low < 0 || got.High > 1 || got.Low > rate || got.High < rate {
				t.Fatalf("Wilson(%d, %d) = %v does not contain %f or leaves 0 to 1", failed, ran, got, rate)
			}
			for _, p := range []float64{got.Low, got.High} {
				if p == 0 || p == 1 {
					continue
				}
				distance := math.Abs(rate-p) / math.Sqrt(p*(1-p)/float64(ran))
				if math.Abs(distance-z95) > 1e-6 {
					t.Errorf("Wilson(%d, %d): %f is %f standard errors away, want %f", failed, ran, p, distance, z95)
				}
			}
		}
	}
}

func TestDetectableRate(t *testing.T) {
	// Calculated with 30-digit decimal arithmetic.
	want := map[int]float64{0: 1, 1: 0.95, 5: 0.450719728, 20: 0.139108341, 59: 0.049507610, 299: 0.009969147}
	for runs, rate := range want {
		if got := DetectableRate(runs); math.Abs(got-rate) > 1e-9 {
			t.Errorf("DetectableRate(%d) = %.9f, want %.9f", runs, got, rate)
		}
	}
}

func TestRunsNeeded(t *testing.T) {
	// The table in the project's design notes.
	for rate, want := range map[float64]int{0.10: 29, 0.05: 59, 0.02: 149, 0.01: 299} {
		got := RunsNeeded(rate)
		if got != want {
			t.Errorf("RunsNeeded(%g) = %d, want %d", rate, got, want)
		}
		// The two functions must agree: got runs are enough, one fewer is not.
		if DetectableRate(got) > rate || DetectableRate(got-1) <= rate {
			t.Errorf("DetectableRate does not agree that %d runs are needed for %g", got, rate)
		}
	}
}
