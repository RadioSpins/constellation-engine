package constellation

import (
	"encoding/binary"
	"testing"
)

// peakSeq is a small, time-ordered peak sequence used to drive the hashers
// directly without going through the FFT.
func peakSeq() []Peak {
	return []Peak{
		{TimeFrame: 0, FreqBin: 10, Magnitude: 1.0},
		{TimeFrame: 2, FreqBin: 20, Magnitude: 0.9},
		{TimeFrame: 4, FreqBin: 30, Magnitude: 0.8},
		{TimeFrame: 6, FreqBin: 40, Magnitude: 0.7},
	}
}

// TestHashPeaks_legacyMatchesPairHashes proves the config-aware hasher with the
// zero (default) config returns exactly the same hashes as the legacy PairHashes —
// the byte-for-byte production-fingerprint invariant for the hashing stage.
func TestHashPeaks_legacyMatchesPairHashes(t *testing.T) {
	peaks := peakSeq()
	legacy := PairHashes(peaks, 10, 5)
	viaConfig := hashPeaks(peaks, 10, 5, peakConfig{})

	if len(legacy) != len(viaConfig) {
		t.Fatalf("hash count differs: legacy=%d config=%d", len(legacy), len(viaConfig))
	}
	for i := range legacy {
		if legacy[i].AnchorFrame != viaConfig[i].AnchorFrame {
			t.Fatalf("hash %d anchor differs", i)
		}
		for j := range legacy[i].Bytes {
			if legacy[i].Bytes[j] != viaConfig[i].Bytes[j] {
				t.Fatalf("hash %d byte %d differs: legacy=%d config=%d", i, j, legacy[i].Bytes[j], viaConfig[i].Bytes[j])
			}
		}
	}
}

// TestHashPeaks_twoPeak_paddingZero confirms the legacy 2-peak hash leaves the two
// padding bytes (6:8) zero — the spare capacity the triplet mode reuses.
func TestHashPeaks_twoPeak_paddingZero(t *testing.T) {
	hashes := hashPeaks(peakSeq(), 10, 5, peakConfig{})
	if len(hashes) == 0 {
		t.Fatal("expected hashes")
	}
	for i, h := range hashes {
		if h.Bytes[6] != 0 || h.Bytes[7] != 0 {
			t.Errorf("hash %d: 2-peak padding bytes must be zero, got [%d %d]", i, h.Bytes[6], h.Bytes[7])
		}
	}
}

// TestHashPeaks_triplet_usesPaddingBytes verifies triplet hashing writes into the
// formerly-zero padding bytes (6:8), raising the hash entropy.
func TestHashPeaks_triplet_usesPaddingBytes(t *testing.T) {
	cfg := peakConfig{triplet: true}
	hashes := hashPeaks(peakSeq(), 10, 5, cfg)
	if len(hashes) == 0 {
		t.Fatal("expected triplet hashes")
	}
	// At least one hash must use the padding bytes for the second target; with three
	// distinct freq bins available after each anchor, the first anchor certainly does.
	usedPadding := false
	for _, h := range hashes {
		if h.Bytes[6] != 0 || h.Bytes[7] != 0 {
			usedPadding = true
		}
	}
	if !usedPadding {
		t.Error("triplet hashing must populate the formerly-zero padding bytes")
	}
}

// TestHashPeaks_triplet_distinctFromTwoPeak verifies the triplet hash differs from
// the 2-peak hash for the same anchor/target pair (it carries the extra third-peak
// information), so the two tiers are genuinely different keys.
func TestHashPeaks_triplet_distinctFromTwoPeak(t *testing.T) {
	peaks := peakSeq()
	two := hashPeaks(peaks, 10, 5, peakConfig{})
	three := hashPeaks(peaks, 10, 5, peakConfig{triplet: true})

	twoKeys := map[string]bool{}
	for _, h := range two {
		twoKeys[string(h.Bytes)] = true
	}
	overlap := 0
	for _, h := range three {
		if twoKeys[string(h.Bytes)] {
			overlap++
		}
	}
	if overlap == len(three) {
		t.Error("triplet hashes must not be byte-identical to the 2-peak hashes")
	}
}

// TestHashPeaks_triplet_anchorPreserved verifies the triplet hash keeps the anchor
// frame and the first (f1,f2,dt1) bytes intact, so it still aligns by time-offset.
func TestHashPeaks_triplet_anchorPreserved(t *testing.T) {
	peaks := peakSeq()
	three := hashPeaks(peaks, 10, 5, peakConfig{triplet: true})
	if len(three) == 0 {
		t.Fatal("expected triplet hashes")
	}
	// The first anchor is at frame 0 with f1=10; its first hash should encode f1=10.
	h := three[0]
	if h.AnchorFrame != 0 {
		t.Errorf("anchor frame must be preserved, got %d", h.AnchorFrame)
	}
	f1 := binary.LittleEndian.Uint16(h.Bytes[0:2])
	if f1 != 10 {
		t.Errorf("triplet hash must preserve f1=10 in bytes[0:2], got %d", f1)
	}
}
