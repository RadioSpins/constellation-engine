package constellation_test

import (
	"testing"

	"github.com/RadioSpins/constellation-engine/constellation"
)

const (
	envFingerprintLegacy            = "RADIOSPINS_FINGERPRINT_LEGACY"
	envPeakLocalMaxima              = "RADIOSPINS_PEAK_LOCAL_MAXIMA"
	envPeakAmplitudeFloorFraction   = "RADIOSPINS_PEAK_AMPLITUDE_FLOOR_FRACTION"
	envPeakMinFreqHz                = "RADIOSPINS_PEAK_MIN_FREQ_HZ"
	envHashTriplet                  = "RADIOSPINS_HASH_TRIPLET"
	envMatchThreshold               = "RADIOSPINS_MATCH_THRESHOLD"
	envMinAlignedHashes             = "RADIOSPINS_FP_MIN_ALIGNED_HASHES"
	envMinSharpnessMargin           = "RADIOSPINS_FP_MIN_SHARPNESS_MARGIN"
	envMaxDeltaSpread               = "RADIOSPINS_FP_MAX_DELTA_SPREAD"
	envMinCoverageFrames            = "RADIOSPINS_FP_MIN_COVERAGE_FRAMES"
	defaultFingerprintCompatibility = "constellation/fingerprint/v1;localMaxima=true;amplitudeFloorFraction=0.1;minFreqHz=300;triplet=false"
)

func TestFingerprintCompatibilityVersionDefaultIsStableAndNonempty(t *testing.T) {
	clearFingerprintEnvironment(t)

	got := constellation.FingerprintCompatibilityVersion()
	if got == "" {
		t.Fatal("FingerprintCompatibilityVersion() must not be empty")
	}
	if got != defaultFingerprintCompatibility {
		t.Fatalf("FingerprintCompatibilityVersion() = %q, want stable default %q", got, defaultFingerprintCompatibility)
	}
	if again := constellation.FingerprintCompatibilityVersion(); again != got {
		t.Fatalf("FingerprintCompatibilityVersion() changed between calls: first=%q second=%q", got, again)
	}
}

func TestFingerprintCompatibilityVersionLegacyDiffersAndOverridesEveryKnob(t *testing.T) {
	clearFingerprintEnvironment(t)
	defaultVersion := constellation.FingerprintCompatibilityVersion()

	t.Setenv(envFingerprintLegacy, "true")
	legacyVersion := constellation.FingerprintCompatibilityVersion()
	if legacyVersion == defaultVersion {
		t.Fatalf("legacy version = default version %q", legacyVersion)
	}

	t.Setenv(envPeakLocalMaxima, "true")
	t.Setenv(envPeakAmplitudeFloorFraction, "0.25")
	t.Setenv(envPeakMinFreqHz, "450")
	t.Setenv(envHashTriplet, "true")
	if got := constellation.FingerprintCompatibilityVersion(); got != legacyVersion {
		t.Fatalf("legacy rollback must override all fingerprint knobs: got=%q want=%q", got, legacyVersion)
	}
}

func TestFingerprintCompatibilityVersionChangesForResolvedOverrides(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "amplitude floor", key: envPeakAmplitudeFloorFraction, value: "0.25"},
		{name: "minimum frequency", key: envPeakMinFreqHz, value: "450"},
		{name: "triplet hashing", key: envHashTriplet, value: "true"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearFingerprintEnvironment(t)
			defaultVersion := constellation.FingerprintCompatibilityVersion()
			t.Setenv(tt.key, tt.value)

			if got := constellation.FingerprintCompatibilityVersion(); got == defaultVersion {
				t.Fatalf("%s override did not change compatibility version %q", tt.name, got)
			}
		})
	}
}

func TestFingerprintCompatibilityVersionChangesForLocalMaximaToggle(t *testing.T) {
	clearFingerprintEnvironment(t)
	t.Setenv(envPeakAmplitudeFloorFraction, "0")
	t.Setenv(envPeakLocalMaxima, "true")
	localMaximaVersion := constellation.FingerprintCompatibilityVersion()

	t.Setenv(envPeakLocalMaxima, "false")
	topNVersion := constellation.FingerprintCompatibilityVersion()
	if topNVersion == localMaximaVersion {
		t.Fatalf("local-maxima toggle did not change compatibility version %q", topNVersion)
	}
}

func TestFingerprintCompatibilityVersionDistinguishesCloseFloatConfigs(t *testing.T) {
	clearFingerprintEnvironment(t)
	t.Setenv(envPeakAmplitudeFloorFraction, "0.1000001")
	first := constellation.FingerprintCompatibilityVersion()

	t.Setenv(envPeakAmplitudeFloorFraction, "0.1000002")
	second := constellation.FingerprintCompatibilityVersion()
	if second == first {
		t.Fatalf("distinct resolved float configs produced the same compatibility version %q", first)
	}
}

func TestFingerprintCompatibilityVersionNormalizesSignedZero(t *testing.T) {
	for _, key := range []string{envPeakAmplitudeFloorFraction, envPeakMinFreqHz} {
		t.Run(key, func(t *testing.T) {
			clearFingerprintEnvironment(t)
			t.Setenv(key, "0")
			positiveZero := constellation.FingerprintCompatibilityVersion()

			t.Setenv(key, "-0")
			negativeZero := constellation.FingerprintCompatibilityVersion()
			if negativeZero != positiveZero {
				t.Fatalf("equivalent signed-zero configs differ: positive=%q negative=%q", positiveZero, negativeZero)
			}
		})
	}
}

func TestFingerprintCompatibilityVersionExplicitDefaultsEqualImplicitDefaults(t *testing.T) {
	clearFingerprintEnvironment(t)
	implicit := constellation.FingerprintCompatibilityVersion()

	t.Setenv(envPeakLocalMaxima, "TRUE")
	t.Setenv(envPeakAmplitudeFloorFraction, "0.10000000000000000")
	t.Setenv(envPeakMinFreqHz, "3e2")
	t.Setenv(envHashTriplet, "0")
	if explicit := constellation.FingerprintCompatibilityVersion(); explicit != implicit {
		t.Fatalf("explicit default config = %q, want implicit default %q", explicit, implicit)
	}
}

func TestFingerprintCompatibilityVersionIgnoresMatchAndFalsePositiveGates(t *testing.T) {
	clearFingerprintEnvironment(t)
	defaultVersion := constellation.FingerprintCompatibilityVersion()

	t.Setenv(envMatchThreshold, "0.208")
	t.Setenv(envMinAlignedHashes, "25")
	t.Setenv(envMinSharpnessMargin, "4.5")
	t.Setenv(envMaxDeltaSpread, "2.5")
	t.Setenv(envMinCoverageFrames, "1378")
	if got := constellation.FingerprintCompatibilityVersion(); got != defaultVersion {
		t.Fatalf("match and false-positive gates changed compatibility version: got=%q want=%q", got, defaultVersion)
	}
}

func clearFingerprintEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		envFingerprintLegacy,
		envPeakLocalMaxima,
		envPeakAmplitudeFloorFraction,
		envPeakMinFreqHz,
		envHashTriplet,
	} {
		t.Setenv(key, "")
	}
}
