package constellation

import (
	"log"
	"os"
	"strconv"
)

// Environment variables controlling the false-positive gates. Every gate ships
// DISABLED by default: an unset (or non-positive) threshold means "do not apply
// this gate", so live detection behavior is unchanged until the ROC harness
// derives an operating point and these are set via the launchd plist.
const (
	// envMinAlignedHashes is the absolute aligned-hit floor (control 2): reject when
	// BestBucketCount is below it, regardless of the confidence ratio.
	envMinAlignedHashes = "RADIOSPINS_FP_MIN_ALIGNED_HASHES"
	// envMinSharpnessMargin is the dominance margin (control 1): reject when
	// BestBucketCount / SecondBestCount is below it (a sharp peak dwarfs its runner-up).
	envMinSharpnessMargin = "RADIOSPINS_FP_MIN_SHARPNESS_MARGIN"
	// envMaxDeltaSpread is the sharpness ceiling (control 1): reject when DeltaSpread
	// exceeds it (a diffuse smear of offsets, not a coherent alignment).
	envMaxDeltaSpread = "RADIOSPINS_FP_MAX_DELTA_SPREAD"
	// envMinCoverageFrames is the temporal-coverage floor (control 3): reject when the
	// winning bucket's AnchorFrame span is below it. At hopSize=256 / sampleRate=44100,
	// one frame ≈ 5.8 ms, so ~8 s of coverage ≈ 1378 frames (see spectrogram.go:9-14).
	envMinCoverageFrames = "RADIOSPINS_FP_MIN_COVERAGE_FRAMES"
)

// fpGates holds the resolved gate thresholds. A zero value in any field means the
// corresponding gate is disabled.
type fpGates struct {
	minAlignedHashes   int
	minSharpnessMargin float64
	maxDeltaSpread     float64
	minCoverageFrames  int
}

// gatesFromEnv reads the gate thresholds from the environment, following the
// existing *FromEnv / launchd-plist override convention. Unset values leave the
// gate disabled. A value that is SET but does not parse (or is negative) is a
// misconfiguration on a live system — it is logged loudly and the gate is left
// disabled rather than silently coerced.
func gatesFromEnv() fpGates {
	return fpGates{
		minAlignedHashes:   resolveInt(envMinAlignedHashes),
		minSharpnessMargin: resolveFloat(envMinSharpnessMargin),
		maxDeltaSpread:     resolveFloat(envMaxDeltaSpread),
		minCoverageFrames:  resolveInt(envMinCoverageFrames),
	}
}

// resolveInt returns the parsed int threshold, warning when the var is set but
// invalid (so the gate silently disabling itself does not go unnoticed in prod).
func resolveInt(key string) int {
	v, ok, set := parseEnvInt(key)
	if set && !ok {
		log.Printf("constellation: %s is set but not a valid non-negative integer (%q); gate DISABLED", key, os.Getenv(key))
	}
	return v
}

// resolveFloat is the float counterpart to resolveInt.
func resolveFloat(key string) float64 {
	return resolveFloatDefault(key, 0)
}

// resolveFloatDefault is resolveFloat with a configurable default for the unset
// case, so a knob that is now on-by-default falls back to that default value rather
// than 0 when its env var is absent. A value that is set but invalid keeps the
// default and is logged loudly (a misconfigured live flag must not silently change
// behavior).
func resolveFloatDefault(key string, def float64) float64 {
	v, ok, set := parseEnvFloat(key)
	if !set {
		return def
	}
	if !ok {
		log.Printf("constellation: %s is set but not a valid non-negative number (%q); using default %v", key, os.Getenv(key), def)
		return def
	}
	return v
}

// rejectedByFalsePositiveGates returns true when any ENABLED gate rejects the
// candidate. Disabled gates (zero threshold) never reject, so the default config
// is a no-op and live behavior is preserved.
func rejectedByFalsePositiveGates(r *MatchResult, hashCount int, g fpGates) bool {
	// Control 2 — absolute aligned-hash floor.
	if g.minAlignedHashes > 0 && r.BestBucketCount < g.minAlignedHashes {
		return true
	}

	// Control 1 — offset-consistency / sharpness. Either the dominance margin is too
	// small or the delta spread is too wide.
	if g.minSharpnessMargin > 0 {
		// A zero second-best bucket means a perfectly isolated peak: treat it as
		// maximally sharp (passes the margin), avoiding a divide-by-zero rejection.
		if r.SecondBestCount > 0 {
			margin := float64(r.BestBucketCount) / float64(r.SecondBestCount)
			if margin < g.minSharpnessMargin {
				return true
			}
		}
	}
	if g.maxDeltaSpread > 0 && r.DeltaSpread > g.maxDeltaSpread {
		return true
	}

	// Control 3 — temporal coverage. Only meaningful when the store supplied a span
	// (CoverageFrames > 0); a store that cannot report coverage leaves it at 0 and
	// this gate degrades off rather than rejecting every match.
	if g.minCoverageFrames > 0 && r.CoverageFrames > 0 && r.CoverageFrames < g.minCoverageFrames {
		return true
	}

	return false
}

// parseEnvInt reads an integer env var. It returns (value, ok, set): set is true
// when the var is present at all; ok is true only when it parsed to a valid
// non-negative integer. On any failure value is 0 so the caller's gate stays off.
func parseEnvInt(key string) (value int, ok bool, set bool) {
	v := os.Getenv(key)
	if v == "" {
		return 0, false, false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, false, true
	}
	return n, true, true
}

// parseEnvFloat is the float counterpart to parseEnvInt.
func parseEnvFloat(key string) (value float64, ok bool, set bool) {
	v := os.Getenv(key)
	if v == "" {
		return 0, false, false
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0, false, true
	}
	return f, true, true
}
