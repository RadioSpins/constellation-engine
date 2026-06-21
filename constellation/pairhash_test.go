package constellation

import (
	"testing"
)

func TestPairHashes_nonEmpty(t *testing.T) {
	peaks := []Peak{
		{TimeFrame: 0, FreqBin: 10, Magnitude: 1.0},
		{TimeFrame: 1, FreqBin: 20, Magnitude: 0.8},
		{TimeFrame: 5, FreqBin: 30, Magnitude: 0.7},
	}
	hashes := PairHashes(peaks, 20, 5)
	if len(hashes) == 0 {
		t.Fatal("expected non-empty hashes")
	}
}

func TestPairHashes_hashLength(t *testing.T) {
	peaks := []Peak{
		{TimeFrame: 0, FreqBin: 10, Magnitude: 1.0},
		{TimeFrame: 3, FreqBin: 20, Magnitude: 0.8},
	}
	hashes := PairHashes(peaks, 20, 5)
	for i, h := range hashes {
		if len(h.Bytes) != 8 {
			t.Errorf("hash %d: expected 8 bytes, got %d", i, len(h.Bytes))
		}
	}
}

func TestPairHashes_anchorFrameSet(t *testing.T) {
	peaks := []Peak{
		{TimeFrame: 7, FreqBin: 10, Magnitude: 1.0},
		{TimeFrame: 9, FreqBin: 20, Magnitude: 0.8},
	}
	hashes := PairHashes(peaks, 20, 5)
	if len(hashes) == 0 {
		t.Fatal("expected at least one hash")
	}
	for _, h := range hashes {
		if h.AnchorFrame != 7 {
			t.Errorf("expected AnchorFrame=7, got %d", h.AnchorFrame)
		}
	}
}

func TestPairHashes_targetZoneRespected(t *testing.T) {
	peaks := []Peak{
		{TimeFrame: 0, FreqBin: 10, Magnitude: 1.0},
		{TimeFrame: 15, FreqBin: 20, Magnitude: 0.8},
		{TimeFrame: 25, FreqBin: 30, Magnitude: 0.7},
		{TimeFrame: 50, FreqBin: 40, Magnitude: 0.6},
	}
	// targetZoneFrames=20, fanOut=5
	// (t=0) pairs with (t=15): dt=15 ∈ [1,20] ✓
	// (t=15) pairs with (t=25): dt=10 ∈ [1,20] ✓
	// (t=0) pairs with (t=25): dt=25 > 20 ✗ (break)
	// anything with (t=50): dt > 20 ✗
	hashes := PairHashes(peaks, 20, 5)
	if len(hashes) != 2 {
		t.Errorf("expected 2 hashes, got %d", len(hashes))
	}
}

func TestPairHashes_noPairingWithSelf(t *testing.T) {
	peaks := []Peak{
		{TimeFrame: 0, FreqBin: 10, Magnitude: 1.0},
	}
	hashes := PairHashes(peaks, 20, 5)
	if len(hashes) != 0 {
		t.Errorf("single peak should produce 0 pairs, got %d", len(hashes))
	}
}

func TestPairHashes_fanOutRespected(t *testing.T) {
	peaks := []Peak{{TimeFrame: 0, FreqBin: 1, Magnitude: 1.0}}
	for i := 1; i <= 10; i++ {
		peaks = append(peaks, Peak{TimeFrame: i, FreqBin: i + 1, Magnitude: float64(10 - i)})
	}
	hashes := PairHashes(peaks, 20, 3)
	// Total: 11 anchors each with up to 3 pairs ≤ 33
	if len(hashes) > 33 {
		t.Errorf("expected at most 33 hashes, got %d", len(hashes))
	}
}

func TestExtractHashes_newImpl_nonEmpty(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	hashes, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hashes) == 0 {
		t.Fatal("expected non-empty hashes from new implementation")
	}
}

func TestExtractHashes_newImpl_deterministic(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	h1, err := ExtractHashes(wav)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := ExtractHashes(wav)
	if err != nil {
		t.Fatal(err)
	}
	if len(h1) != len(h2) {
		t.Fatalf("non-deterministic: different counts %d vs %d", len(h1), len(h2))
	}
	for i := range h1 {
		if h1[i].AnchorFrame != h2[i].AnchorFrame {
			t.Fatalf("hash %d AnchorFrame differs between runs", i)
		}
		for j := range h1[i].Bytes {
			if h1[i].Bytes[j] != h2[i].Bytes[j] {
				t.Fatalf("hash %d bytes differ between runs", i)
			}
		}
	}
}

func TestExtractHashes_differentContent_lowOverlap(t *testing.T) {
	wavA := generateSineWAV(440, 1.0, 44100)  // A4 note
	wavB := generateSineWAV(2000, 1.0, 44100) // 2kHz tone

	hashesA, err := ExtractHashes(wavA)
	if err != nil {
		t.Fatal(err)
	}
	hashesB, err := ExtractHashes(wavB)
	if err != nil {
		t.Fatal(err)
	}

	setA := make(map[string]struct{}, len(hashesA))
	for _, h := range hashesA {
		setA[string(h.Bytes)] = struct{}{}
	}

	overlap := 0
	for _, h := range hashesB {
		if _, ok := setA[string(h.Bytes)]; ok {
			overlap++
		}
	}

	totalA := len(hashesA)
	if totalA == 0 {
		t.Fatal("hashesA is empty")
	}
	pct := float64(overlap) / float64(totalA)
	if pct >= 0.05 {
		t.Errorf("different tones share %.1f%% hashes (expected < 5%%)", pct*100)
	}
}
