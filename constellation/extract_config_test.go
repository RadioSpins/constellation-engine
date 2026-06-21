package constellation

import (
	"testing"
)

// TestExtractHashes_legacyRollback_byteForByte is the rollback guardrail: with
// RADIOSPINS_FINGERPRINT_LEGACY=1, ExtractHashes must produce exactly the hashes the
// legacy engine produced (FindPeaks → PairHashes, the top-N / 2-peak algorithm),
// proving the legacy fingerprint stays reachable byte-for-byte after the default
// flipped to the new algorithm.
func TestExtractHashes_legacyRollback_byteForByte(t *testing.T) {
	t.Setenv(envFingerprintLegacy, "1")
	wav := generateSineWAV(1000, 1.0, 44100)

	got, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes: %v", err)
	}

	// Reconstruct the legacy output independently of the config path.
	spec := Spectrogram(wav, sampleRate)
	legacyPeaks := FindPeaks(spec, sampleRate, 3)
	want := PairHashes(legacyPeaks, 10, 5)

	if len(got) != len(want) {
		t.Fatalf("hash count changed under legacy rollback: got=%d want=%d", len(got), len(want))
	}
	for i := range want {
		if got[i].AnchorFrame != want[i].AnchorFrame {
			t.Fatalf("hash %d anchor changed under legacy rollback", i)
		}
		for j := range want[i].Bytes {
			if got[i].Bytes[j] != want[i].Bytes[j] {
				t.Fatalf("hash %d byte %d changed under legacy rollback: got=%d want=%d",
					i, j, got[i].Bytes[j], want[i].Bytes[j])
			}
		}
	}
	// And the padding bytes must still be zero (no triplet under legacy rollback).
	for i, h := range got {
		if h.Bytes[6] != 0 || h.Bytes[7] != 0 {
			t.Fatalf("hash %d: padding non-zero under legacy rollback: [%d %d]", i, h.Bytes[6], h.Bytes[7])
		}
	}
}

// TestExtractHashes_defaultDiffersFromLegacy verifies the NEW default actually
// changes the fingerprint versus the legacy rollback — fewer hashes (local-maxima +
// amplitude floor drop the top-N noise candidates). The default does NOT use triplet
// hashing, so its padding bytes stay zero (the localmax-only operating point). This
// is the positive proof that the new algorithm is the active default when unset.
func TestExtractHashes_defaultDiffersFromLegacy(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)

	// New default (env unset).
	newDefault, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes new default: %v", err)
	}

	// Legacy via the rollback flag.
	t.Setenv(envFingerprintLegacy, "1")
	legacy, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes legacy rollback: %v", err)
	}

	if len(newDefault) == 0 {
		t.Fatal("new default must still produce peaks on a pure tone")
	}
	if len(newDefault) >= len(legacy) {
		t.Errorf("new default should emit fewer hashes than legacy on a pure tone: new=%d legacy=%d",
			len(newDefault), len(legacy))
	}

	// The localmax-only default keeps 2-peak hashing, so the padding bytes stay zero.
	for i, h := range newDefault {
		if h.Bytes[6] != 0 || h.Bytes[7] != 0 {
			t.Fatalf("hash %d: default must not use triplet padding (got [%d %d])", i, h.Bytes[6], h.Bytes[7])
		}
	}
}

// TestExtractHashes_tripletOptIn_setsPadding verifies RADIOSPINS_HASH_TRIPLET=1 turns
// on the triplet tier on top of the new local-maxima default: the hash count stays
// the local-maxima count (same peak set, not the legacy top-N count) while some hash
// now carries non-zero padding, confirming the knob adds only the triplet dimension.
func TestExtractHashes_tripletOptIn_setsPadding(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)

	def, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes new default: %v", err)
	}

	t.Setenv(envHashTriplet, "1")
	withTriplet, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes triplet on: %v", err)
	}

	// Same local-maxima peak set, so the same number of hashes.
	if len(withTriplet) != len(def) {
		t.Errorf("enabling triplet must keep the local-maxima hash count: default=%d triplet=%d",
			len(def), len(withTriplet))
	}
	triplet := false
	for _, h := range withTriplet {
		if h.Bytes[6] != 0 || h.Bytes[7] != 0 {
			triplet = true
			break
		}
	}
	if !triplet {
		t.Error("RADIOSPINS_HASH_TRIPLET=1 must produce some non-zero triplet padding")
	}
}

// TestExtractHashes_amplitudeFloorOverride_changesHashes verifies an explicit floor
// override still reshapes the peak set off the new default (the harness tunes it).
func TestExtractHashes_amplitudeFloorOverride_changesHashes(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)

	def, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes new default: %v", err)
	}

	// A much higher floor admits fewer peaks than the 0.1 default.
	t.Setenv(envPeakAmplitudeFloorFraction, "0.5")
	raised, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("ExtractHashes raised floor: %v", err)
	}

	if len(raised) > len(def) {
		t.Errorf("a higher amplitude floor should not increase the hash count: default=%d raised=%d",
			len(def), len(raised))
	}
}
