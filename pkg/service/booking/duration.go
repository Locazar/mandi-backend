package booking

import (
	"math"
	"sort"
)

// Percentile returns the nearest-rank percentile (0..100) of samples (minutes).
// Returns 0 for an empty input. p must be in [1,100]; values outside are clamped.
func Percentile(samples []int, p int) int {
	n := len(samples)
	if n == 0 {
		return 0
	}
	if p < 1 {
		p = 1
	}
	if p > 100 {
		p = 100
	}
	sorted := make([]int, n)
	copy(sorted, samples)
	sort.Ints(sorted)
	// nearest-rank: rank = ceil(p/100 * n), 1-indexed.
	rank := int(math.Ceil(float64(p) / 100.0 * float64(n)))
	if rank < 1 {
		rank = 1
	}
	if rank > n {
		rank = n
	}
	return sorted[rank-1]
}

// DurationEstimate holds the learned/fallback service-time percentiles for a
// (resource, service) pair, in minutes.
type DurationEstimate struct {
	P50 int
	P80 int
}

// EstimateDuration computes P50/P80 from samples per spec §5.1. When there are
// fewer than minSamples, both percentiles fall back to
// menuDurationMin * fallbackMultiplier (rounded).
//
// planningPercentile / predictionPercentile are read from config by the caller
// and passed here so nothing is hardcoded.
func EstimateDuration(samples []int, menuDurationMin, minSamples int, fallbackMultiplier float64, predictionPct, planningPct int) DurationEstimate {
	if len(samples) < minSamples {
		fb := int(math.Round(float64(menuDurationMin) * fallbackMultiplier))
		return DurationEstimate{P50: fb, P80: fb}
	}
	return DurationEstimate{
		P50: Percentile(samples, predictionPct),
		P80: Percentile(samples, planningPct),
	}
}

// AppendSample appends one actual-minutes sample and trims to the most recent
// historySamples. Returns the new slice (does not mutate the input).
func AppendSample(samples []int, actualMin, historySamples int) []int {
	out := append(append([]int(nil), samples...), actualMin)
	if historySamples > 0 && len(out) > historySamples {
		out = out[len(out)-historySamples:]
	}
	return out
}
