package constellation

import (
	"math"
	"testing"
)

// generateChordWAV creates a 44-byte WAV header + mono 16-bit PCM containing the
// sum of several sine partials (a crude polyphonic / chord signal), normalized to
// avoid clipping. It exercises the peak picker on a multi-tone spectrum rather than
// the single-bin spectrum of generateSineWAV.
func generateChordWAV(freqsHz []float64, durationSecs float64, sampleRate int) []byte {
	numSamples := int(durationSecs * float64(sampleRate))
	dataSize := numSamples * 2
	totalSize := 44 + dataSize

	buf := make([]byte, totalSize)
	copy(buf[0:4], []byte("RIFF"))
	putU32LE(buf[4:], uint32(totalSize-8))
	copy(buf[8:12], []byte("WAVE"))
	copy(buf[12:16], []byte("fmt "))
	putU32LE(buf[16:], 16)
	putU16LE(buf[20:], 1)
	putU16LE(buf[22:], 1)
	putU32LE(buf[24:], uint32(sampleRate))
	putU32LE(buf[28:], uint32(sampleRate*2))
	putU16LE(buf[32:], 2)
	putU16LE(buf[34:], 16)
	copy(buf[36:40], []byte("data"))
	putU32LE(buf[40:], uint32(dataSize))

	norm := 0.9 / float64(len(freqsHz))
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		var v float64
		for _, f := range freqsHz {
			v += math.Sin(2 * math.Pi * f * t)
		}
		sample := int16(v * 32767 * norm)
		buf[44+i*2] = byte(sample)
		buf[44+i*2+1] = byte(sample >> 8)
	}
	return buf
}

// TestExtractHashes_polyphonic_localMaximaPicksMultiplePartials verifies the
// local-maxima picker recovers several distinct partials from a chord (not just the
// single loudest bin and its sort-order neighbors), producing peaks at multiple
// well-separated frequency bins.
func TestExtractHashes_polyphonic_localMaximaPicksMultiplePartials(t *testing.T) {
	// A major triad well inside the band: 500, 1500, 3000 Hz.
	wav := generateChordWAV([]float64{500, 1500, 3000}, 1.0, 44100)
	spec := Spectrogram(wav, 44100)

	cfg := peakConfig{localMaxima: true, amplitudeFloorFraction: 0.1}
	peaks := findPeaksConfig(spec, 44100, 5, cfg)

	binHz := 44100.0 / float64(fftSize)
	wantBins := map[int]bool{}
	for _, f := range []float64{500, 1500, 3000} {
		wantBins[int(math.Round(f/binHz))] = true
	}

	seen := map[int]int{}
	for _, p := range peaks {
		seen[p.FreqBin]++
	}
	hits := 0
	for b := range wantBins {
		// Allow ±1 bin of spectral leakage tolerance.
		if seen[b] > 0 || seen[b-1] > 0 || seen[b+1] > 0 {
			hits++
		}
	}
	if hits < 2 {
		t.Errorf("local-maxima picker recovered %d/3 chord partials; bins seen=%v", hits, seen)
	}
}

// TestMatch_polyphonic_sameChordMatches_differentChordDoesNot is a discrimination
// test beyond pure sine tones: a chord matches itself but not a different chord,
// under the local-maxima + amplitude-floor algorithm.
func TestMatch_polyphonic_sameChordMatches_differentChordDoesNot(t *testing.T) {
	t.Setenv(envPeakAmplitudeFloorFraction, "0.1")

	chordA := generateChordWAV([]float64{440, 554, 659}, 3.0, 44100) // A major
	chordB := generateChordWAV([]float64{523, 622, 784}, 3.0, 44100) // C minor-ish

	store := newSQLiteStore(t)
	if _, err := IndexSong(store, "chord-A", chordA); err != nil {
		t.Fatalf("IndexSong: %v", err)
	}

	self, err := Match(store, chordA)
	if err != nil {
		t.Fatalf("Match self: %v", err)
	}
	if self == nil || self.SongID != "chord-A" {
		t.Fatalf("chord must match itself, got %+v", self)
	}

	other, err := Match(store, chordB)
	if err != nil {
		t.Fatalf("Match other: %v", err)
	}
	if other != nil {
		t.Errorf("different chord must not match chord-A, got %+v (conf %.4f)", other, other.Confidence)
	}
}
