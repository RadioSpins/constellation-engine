package constellation

import (
	"testing"
)

// TestFindPeaksConfig_legacyMatchesFindPeaks proves the config-aware picker with a
// zero (default) config returns exactly the same peaks as the legacy FindPeaks, so
// the production fingerprint is byte-for-byte unchanged when no flag is set.
func TestFindPeaksConfig_legacyMatchesFindPeaks(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	spec := Spectrogram(wav, 44100)

	legacy := FindPeaks(spec, 44100, 3)
	viaConfig := findPeaksConfig(spec, 44100, 3, peakConfig{})

	if len(legacy) != len(viaConfig) {
		t.Fatalf("peak count differs: legacy=%d config=%d", len(legacy), len(viaConfig))
	}
	for i := range legacy {
		if legacy[i] != viaConfig[i] {
			t.Fatalf("peak %d differs: legacy=%+v config=%+v", i, legacy[i], viaConfig[i])
		}
	}
}

// TestFindPeaksConfig_silentFrameEmitsZeroPeaks verifies that with local-maxima
// picking and an amplitude floor, a near-silent frame yields no peaks — the
// honesty-over-coverage guardrail (#5): no synthesized peaks from silence.
func TestFindPeaksConfig_silentFrameEmitsZeroPeaks(t *testing.T) {
	// One loud frame, one silent frame. The silent frame's bins are all ~0.
	loud := make([]float64, fftSize/2)
	for i := range loud {
		loud[i] = 0.01
	}
	loud[20] = 1.0                       // a clear peak
	silent := make([]float64, fftSize/2) // all zeros
	spec := [][]float64{loud, silent}

	cfg := peakConfig{localMaxima: true, amplitudeFloorFraction: 0.1}
	peaks := findPeaksConfig(spec, 44100, 5, cfg)

	for _, p := range peaks {
		if p.TimeFrame == 1 {
			t.Errorf("silent frame (t=1) must emit no peaks, got peak %+v", p)
		}
	}
	// The loud frame must still emit at least its dominant peak.
	got := 0
	for _, p := range peaks {
		if p.TimeFrame == 0 {
			got++
		}
	}
	if got == 0 {
		t.Error("loud frame (t=0) must still emit at least one peak")
	}
}

// TestFindPeaksConfig_localMaxima_picksTrueMaxima verifies the local-maxima picker
// keeps a bin only if it is greater than its frequency neighbors, rejecting a flat
// shoulder that the legacy top-N picker would have kept.
func TestFindPeaksConfig_localMaxima_picksTrueMaxima(t *testing.T) {
	// A single isolated maximum at bin 30 surrounded by lower bins. The legacy
	// picker would also pick the second/third-highest bins on the slope; the
	// local-maxima picker keeps only true peaks (a bin strictly greater than both
	// neighbors).
	frame := make([]float64, fftSize/2)
	// Bins are kept under the 5000 Hz high cut (maxBin ≈ 58 at 44100/512).
	frame[28] = 0.3
	frame[29] = 0.6
	frame[30] = 1.0 // true local maximum
	frame[31] = 0.6
	frame[32] = 0.3
	frame[50] = 0.8 // a second, separate local maximum (~4307 Hz, in band)
	frame[49] = 0.2
	frame[51] = 0.2
	spec := [][]float64{frame}

	cfg := peakConfig{localMaxima: true, amplitudeFloorFraction: 0.05}
	peaks := findPeaksConfig(spec, 44100, 10, cfg)

	bins := map[int]bool{}
	for _, p := range peaks {
		bins[p.FreqBin] = true
	}
	if !bins[30] {
		t.Error("expected true local maximum at bin 30 to be picked")
	}
	if !bins[50] {
		t.Error("expected true local maximum at bin 50 to be picked")
	}
	// The slope bins (29, 31) are NOT local maxima and must be rejected.
	if bins[29] || bins[31] {
		t.Errorf("slope bins must not be picked as peaks: bins=%v", bins)
	}
}

// TestFindPeaksConfig_bandPassExcludesSubBass verifies the minFreqHz low-cut drops
// peaks below the band edge while keeping in-band peaks.
func TestFindPeaksConfig_bandPassExcludesSubBass(t *testing.T) {
	// At 44100 Hz / 512-point FFT, the bin width is ~86.1 Hz. A 300 Hz low-cut
	// → minBin = ceil(300 / 86.1) ≈ 4, so bins 1-3 must be excluded.
	frame := make([]float64, fftSize/2)
	frame[2] = 1.0  // sub-bass, ~172 Hz — must be excluded by a 300 Hz low-cut
	frame[30] = 1.0 // ~2583 Hz — in band, must survive
	spec := [][]float64{frame}

	cfg := peakConfig{localMaxima: true, amplitudeFloorFraction: 0.05, minFreqHz: 300}
	peaks := findPeaksConfig(spec, 44100, 10, cfg)

	for _, p := range peaks {
		if p.FreqBin < 4 {
			t.Errorf("band-pass low-cut must exclude sub-bass bin %d", p.FreqBin)
		}
	}
	found := false
	for _, p := range peaks {
		if p.FreqBin == 30 {
			found = true
		}
	}
	if !found {
		t.Error("in-band peak at bin 30 must survive the band-pass")
	}
}

// TestFindPeaksConfig_legacyKeepsSubBass confirms the legacy path (minFreqHz=0)
// still includes low bins, so default behavior is unchanged.
func TestFindPeaksConfig_legacyKeepsSubBass(t *testing.T) {
	frame := make([]float64, fftSize/2)
	frame[2] = 1.0
	spec := [][]float64{frame}

	peaks := findPeaksConfig(spec, 44100, 10, peakConfig{})
	found := false
	for _, p := range peaks {
		if p.FreqBin == 2 {
			found = true
		}
	}
	if !found {
		t.Error("legacy picker must still include sub-bass bin 2 (no low-cut)")
	}
}
