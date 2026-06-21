package constellation

import (
	"testing"
)

// TestPeakConfigFromEnv_defaultIsNewFingerprint verifies that with NO env vars set
// the resolved config is the NEW production default — local-maxima peak picking, a
// 0.1 per-frame amplitude floor, and a 300 Hz band-pass low-cut. Triplet hashing is
// OFF by default (the localmax-only operating point won on the real-evidence
// re-validation: higher recall at zero false positives). Flipping this default (it
// was the legacy zero value) is the core of the new-fingerprint-default change: an
// unset environment now means "use the hardened algorithm", and the legacy path is
// reachable only via the rollback flag.
func TestPeakConfigFromEnv_defaultIsNewFingerprint(t *testing.T) {
	cfg := peakConfigFromEnv()
	if !cfg.localMaxima {
		t.Error("localMaxima must default to true (new fingerprint)")
	}
	if cfg.amplitudeFloorFraction != defaultAmplitudeFloorFraction {
		t.Errorf("amplitudeFloorFraction must default to %v, got %v",
			defaultAmplitudeFloorFraction, cfg.amplitudeFloorFraction)
	}
	if cfg.minFreqHz != defaultMinFreqHz {
		t.Errorf("minFreqHz must default to %v, got %v", defaultMinFreqHz, cfg.minFreqHz)
	}
	if cfg.triplet {
		t.Error("triplet must default to false (localmax-only won the re-validation)")
	}
}

// TestPeakConfigFromEnv_legacyRollbackFlag verifies the RADIOSPINS_FINGERPRINT_LEGACY
// rollback flag forces the legacy zero config back on, regardless of the new default.
// This is the one-flag rollback path: the legacy 2-peak / top-N algorithm stays
// reachable so a deploy can revert the fingerprint without a code change.
func TestPeakConfigFromEnv_legacyRollbackFlag(t *testing.T) {
	t.Setenv(envFingerprintLegacy, "1")
	cfg := peakConfigFromEnv()
	if cfg.localMaxima {
		t.Error("legacy rollback must disable localMaxima (top-N sort)")
	}
	if cfg.amplitudeFloorFraction != 0 {
		t.Errorf("legacy rollback must zero the amplitude floor, got %v", cfg.amplitudeFloorFraction)
	}
	if cfg.minFreqHz != 0 {
		t.Errorf("legacy rollback must zero the band-pass low-cut, got %v", cfg.minFreqHz)
	}
	if cfg.triplet {
		t.Error("legacy rollback must disable triplet (2-peak hashing)")
	}
}

// TestPeakConfigFromEnv_legacyRollbackWinsOverKnobs verifies the rollback flag is
// authoritative: even with individual peak knobs set, RADIOSPINS_FINGERPRINT_LEGACY
// forces the full legacy config so the rollback is unambiguous.
func TestPeakConfigFromEnv_legacyRollbackWinsOverKnobs(t *testing.T) {
	t.Setenv(envPeakAmplitudeFloorFraction, "0.3")
	t.Setenv(envHashTriplet, "1")
	t.Setenv(envFingerprintLegacy, "1")
	cfg := peakConfigFromEnv()
	if cfg.localMaxima || cfg.triplet || cfg.amplitudeFloorFraction != 0 || cfg.minFreqHz != 0 {
		t.Errorf("legacy rollback must override individual knobs, got %+v", cfg)
	}
}

// TestPeakConfigFromEnv_amplitudeFloorOverride verifies an explicit amplitude-floor
// value still overrides the new default (the harness/spikes tune individual knobs).
func TestPeakConfigFromEnv_amplitudeFloorOverride(t *testing.T) {
	t.Setenv(envPeakAmplitudeFloorFraction, "0.25")
	cfg := peakConfigFromEnv()
	if cfg.amplitudeFloorFraction != 0.25 {
		t.Errorf("expected amplitudeFloorFraction=0.25 (override), got %v", cfg.amplitudeFloorFraction)
	}
	if !cfg.localMaxima {
		t.Error("a positive amplitude floor implies local-maxima picking")
	}
}

// TestPeakConfigFromEnv_minFreqHzOverride verifies an explicit band-pass low-cut
// overrides the new default.
func TestPeakConfigFromEnv_minFreqHzOverride(t *testing.T) {
	t.Setenv(envPeakMinFreqHz, "450")
	cfg := peakConfigFromEnv()
	if cfg.minFreqHz != 450 {
		t.Errorf("expected minFreqHz=450 (override), got %v", cfg.minFreqHz)
	}
}

// TestPeakConfigFromEnv_tripletOptIn verifies triplet hashing can be enabled
// (RADIOSPINS_HASH_TRIPLET=1) on top of the new local-maxima default — the catalog-scale
// scan tier that is opt-in until the catalog grows enough to need it.
func TestPeakConfigFromEnv_tripletOptIn(t *testing.T) {
	t.Setenv(envHashTriplet, "1")
	cfg := peakConfigFromEnv()
	if !cfg.triplet {
		t.Error("RADIOSPINS_HASH_TRIPLET=1 must enable triplet on top of the local-maxima default")
	}
	if !cfg.localMaxima {
		t.Error("enabling triplet must keep the local-maxima default")
	}
}

// TestPeakConfigFromEnv_tripletExplicitOff verifies RADIOSPINS_HASH_TRIPLET=0 keeps
// triplet OFF (which is already the default) while leaving the rest of the new default
// intact — local-maxima, the 0.1 amplitude floor, and the 300 Hz band-pass. This is the
// explicit-baseline form the catalog cross-song-collision test relies on: pinning
// triplet off without disturbing the other new-default knobs, so the localmax-only
// operating point can be selected unambiguously rather than via the implicit default.
func TestPeakConfigFromEnv_tripletExplicitOff(t *testing.T) {
	t.Setenv(envHashTriplet, "0")
	cfg := peakConfigFromEnv()
	if cfg.triplet {
		t.Error("RADIOSPINS_HASH_TRIPLET=0 must keep triplet off")
	}
	if !cfg.localMaxima {
		t.Error("RADIOSPINS_HASH_TRIPLET=0 must leave the local-maxima default on")
	}
	if cfg.amplitudeFloorFraction != defaultAmplitudeFloorFraction {
		t.Errorf("amplitudeFloorFraction must stay at the new default %v, got %v",
			defaultAmplitudeFloorFraction, cfg.amplitudeFloorFraction)
	}
	if cfg.minFreqHz != defaultMinFreqHz {
		t.Errorf("minFreqHz must stay at the new default %v, got %v", defaultMinFreqHz, cfg.minFreqHz)
	}
}
