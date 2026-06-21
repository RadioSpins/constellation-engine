package constellation

import (
	"log"
	"os"
)

// Environment variables controlling the peak-picking and hashing algorithm.
//
// As of the new-fingerprint-default change the NEW hardened algorithm
// (local-maxima peak picking + amplitude floor + band-pass + triplet hashing) is
// the PRODUCTION DEFAULT: an unset environment resolves to it. The legacy
// top-N / 2-peak algorithm is no longer reached implicitly — it stays reachable
// only via the RADIOSPINS_FINGERPRINT_LEGACY rollback flag, so a deploy can revert
// the fingerprint without a code change. The individual RADIOSPINS_PEAK_* /
// RADIOSPINS_HASH_TRIPLET knobs still override the default value-by-value (the ROC
// harness and the offline spikes tune them), but with none set the result is the
// new default rather than the legacy zero value.
//
// Flipping this default shifts the confidence distribution, so it is gated by the
// §11 runbook (re-index the reference catalog, re-derive the record gate and the
// instrumental reverify floor on the new scale, bump radioverify.PolicyVersion).
const (
	// envFingerprintLegacy ("1"/"true") is the ROLLBACK flag: it forces the full
	// legacy config (top-N peak picking, no floor, no band-pass, 2-peak hashing),
	// overriding every other knob, so the previous production fingerprint stays
	// reachable for a no-code rollback.
	envFingerprintLegacy = "RADIOSPINS_FINGERPRINT_LEGACY"
	// envPeakLocalMaxima ("1"/"true") forces true time/frequency local-maxima
	// detection. It is on by default now; setting it has no effect beyond the
	// default, but it remains readable for explicit configs and the harness.
	envPeakLocalMaxima = "RADIOSPINS_PEAK_LOCAL_MAXIMA"
	// envPeakAmplitudeFloorFraction overrides the per-frame amplitude floor (a
	// fraction of the frame's maximum magnitude): a bin must exceed (fraction ×
	// frameMax) to be a peak candidate, so low-energy / near-silent frames emit no
	// peaks. A positive value implies local-maxima picking. Unset uses the default.
	envPeakAmplitudeFloorFraction = "RADIOSPINS_PEAK_AMPLITUDE_FLOOR_FRACTION"
	// envPeakMinFreqHz overrides the band-pass low-cut in Hz: bins below it are
	// excluded in addition to the fixed 5000 Hz high cut. Unset uses the default.
	envPeakMinFreqHz = "RADIOSPINS_PEAK_MIN_FREQ_HZ"
	// envHashTriplet ("1"/"true"/"0"/"false") selects 3-peak (anchor + 2 targets)
	// triplet hashing, packing the second target into the formerly-zero padding
	// bytes of the 8-byte hash. On by default now; set it to 0/false to fall back to
	// the 2-peak landmark hash (the localmax-only operating point) while keeping the
	// rest of the new default.
	envHashTriplet = "RADIOSPINS_HASH_TRIPLET"
)

// New-fingerprint default knob values. These are the production default since the
// new-fingerprint-default change; they match the configuration validated in
// docs/spikes/operating-point-from-real-evidence-2026-06-04.md and
// docs/spikes/new-system-evidence-matchup-2026-06-04.md (local-maxima + amplitude
// floor 0.1 + band-pass 300 Hz). Triplet hashing is NOT in the default: on the real
// evidence the localmax-only operating point reached higher recall at zero false
// positives (R 0.991 vs triplet's 0.981 at their respective 0-FP gates), so the task's
// "prefer triplet only if re-validation shows equal recall + wider margin" condition
// was not met. Triplet stays trivially enableable (RADIOSPINS_HASH_TRIPLET=1) for when
// the catalog grows and its cross-song-collision benefit (proven in the engine catalog
// FP test) outweighs the single-song recall edge. The record gate and reverify floor
// that pair with this default live on the daemon side
// (radioverify.ProductionRecordGate / ProductionInstrumentalReverifyThreshold) — see
// docs/measurement-policy.md §2/§11.
const (
	defaultAmplitudeFloorFraction = 0.1
	defaultMinFreqHz              = 300.0
)

// peakConfig holds the resolved peak-picking and hashing knobs.
type peakConfig struct {
	localMaxima            bool
	amplitudeFloorFraction float64
	minFreqHz              float64
	triplet                bool
}

// legacyPeakConfig is the byte-for-byte legacy algorithm: the top-N-bins-by-magnitude
// peak picker (no amplitude floor, only DC excluded) and 2-peak landmark hashing. It
// is the zero value, kept as a named constructor so the rollback path reads clearly.
func legacyPeakConfig() peakConfig {
	return peakConfig{}
}

// newDefaultPeakConfig is the NEW production default: local-maxima picking, a 0.1
// per-frame amplitude floor, and a 300 Hz band-pass low-cut. Triplet hashing is off
// by default (see the const block above) and opt-in via RADIOSPINS_HASH_TRIPLET=1.
func newDefaultPeakConfig() peakConfig {
	return peakConfig{
		localMaxima:            true,
		amplitudeFloorFraction: defaultAmplitudeFloorFraction,
		minFreqHz:              defaultMinFreqHz,
		triplet:                false,
	}
}

// peakConfigFromEnv resolves the algorithm knobs. With no env vars set it returns the
// NEW default (newDefaultPeakConfig). The RADIOSPINS_FINGERPRINT_LEGACY rollback flag
// forces the legacy zero config and overrides every other knob. Otherwise each knob
// starts from the new default and is overridden value-by-value when its env var is
// set, following the existing gatesFromEnv / launchd-plist override convention. A
// positive amplitude floor implies local-maxima picking.
func peakConfigFromEnv() peakConfig {
	if resolveBool(envFingerprintLegacy) {
		return legacyPeakConfig()
	}

	cfg := newDefaultPeakConfig()
	cfg.localMaxima = resolveBoolDefault(envPeakLocalMaxima, cfg.localMaxima)
	cfg.amplitudeFloorFraction = resolveFloatDefault(envPeakAmplitudeFloorFraction, cfg.amplitudeFloorFraction)
	cfg.minFreqHz = resolveFloatDefault(envPeakMinFreqHz, cfg.minFreqHz)
	cfg.triplet = resolveBoolDefault(envHashTriplet, cfg.triplet)
	if cfg.amplitudeFloorFraction > 0 {
		cfg.localMaxima = true
	}
	return cfg
}

// resolveBool reads a boolean flag env var. A value of "1" or "true"
// (case-insensitive) enables the flag; anything else (including unset) leaves it
// off. A value that is set but unrecognized is logged loudly, mirroring resolveInt,
// so a misconfigured flag on a live system does not silently disable itself.
func resolveBool(key string) bool {
	return resolveBoolDefault(key, false)
}

// resolveBoolDefault is resolveBool with a configurable default for the unset case,
// so a knob that is now on-by-default falls back to that default rather than off
// when its env var is absent.
func resolveBoolDefault(key string, def bool) bool {
	v := os.Getenv(key)
	switch v {
	case "":
		return def
	case "1", "true", "TRUE", "True":
		return true
	case "0", "false", "FALSE", "False":
		return false
	default:
		log.Printf("constellation: %s is set but not a recognized boolean (%q); using default %t", key, v, def)
		return def
	}
}
