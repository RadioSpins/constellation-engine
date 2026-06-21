package constellation

import (
	"math"
	"testing"
)

// generateSineWAV creates a minimal 44-byte WAV header + mono 16-bit PCM sine wave.
func generateSineWAV(freqHz float64, durationSecs float64, sampleRate int) []byte {
	numSamples := int(durationSecs * float64(sampleRate))
	dataSize := numSamples * 2 // 16-bit = 2 bytes per sample
	totalSize := 44 + dataSize

	buf := make([]byte, totalSize)

	// WAV header (44 bytes)
	copy(buf[0:4], []byte("RIFF"))
	putU32LE(buf[4:], uint32(totalSize-8))
	copy(buf[8:12], []byte("WAVE"))
	copy(buf[12:16], []byte("fmt "))
	putU32LE(buf[16:], 16)                    // chunk size
	putU16LE(buf[20:], 1)                     // PCM
	putU16LE(buf[22:], 1)                     // mono
	putU32LE(buf[24:], uint32(sampleRate))    // sample rate
	putU32LE(buf[28:], uint32(sampleRate*2))  // byte rate
	putU16LE(buf[32:], 2)                     // block align
	putU16LE(buf[34:], 16)                    // bits per sample
	copy(buf[36:40], []byte("data"))
	putU32LE(buf[40:], uint32(dataSize))

	// PCM samples
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		sample := int16(math.Sin(2*math.Pi*freqHz*t) * 32767 * 0.9)
		buf[44+i*2] = byte(sample)
		buf[44+i*2+1] = byte(sample >> 8)
	}

	return buf
}

func putU32LE(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
}

func putU16LE(b []byte, v uint16) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
}

func TestHannWindow_length(t *testing.T) {
	w := HannWindow(512)
	if len(w) != 512 {
		t.Fatalf("expected 512 coefficients, got %d", len(w))
	}
}

func TestHannWindow_endpoints(t *testing.T) {
	w := HannWindow(512)
	if math.Abs(w[0]) > 1e-9 {
		t.Errorf("Hann window should be ~0 at index 0, got %f", w[0])
	}
	if math.Abs(w[len(w)-1]) > 1e-9 {
		t.Errorf("Hann window should be ~0 at last index, got %f", w[len(w)-1])
	}
}

func TestHannWindow_peak(t *testing.T) {
	w := HannWindow(512)
	mid := w[256]
	if math.Abs(mid-1.0) > 0.01 {
		t.Errorf("Hann window peak should be ~1.0 at midpoint, got %f", mid)
	}
}

func TestFFTMagnitude_length(t *testing.T) {
	samples := make([]float64, 512)
	mag := FFTMagnitude(samples)
	if len(mag) != 256 { // N/2 useful bins
		t.Fatalf("expected 256 magnitude bins for 512-point FFT, got %d", len(mag))
	}
}

func TestFFTMagnitude_knownTone(t *testing.T) {
	// Generate a pure 1kHz tone at 44100 Hz sample rate in a 512-sample window.
	// Expected peak bin: round(1000 / (44100/512)) = round(11.6) = 12
	n := 512
	sampleRate := 44100.0
	freqHz := 1000.0
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = math.Sin(2 * math.Pi * freqHz * float64(i) / sampleRate)
	}

	// Apply Hann window
	w := HannWindow(n)
	for i := range samples {
		samples[i] *= w[i]
	}

	mag := FFTMagnitude(samples)

	// Find peak bin
	peakBin := 0
	for i, v := range mag {
		if v > mag[peakBin] {
			peakBin = i
		}
	}

	expectedBin := int(math.Round(freqHz / (sampleRate / float64(n))))
	tolerance := 2
	if abs(peakBin-expectedBin) > tolerance {
		t.Errorf("1kHz tone: expected peak at bin %d (±%d), got bin %d", expectedBin, tolerance, peakBin)
	}
}

func TestSpectrogram_shape(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100) // 1 second at 44100 Hz
	spec := Spectrogram(wav, 44100)

	if len(spec) == 0 {
		t.Fatal("spectrogram has no frames")
	}
	// Each frame should have fftSize/2 = 256 bins
	for i, frame := range spec {
		if len(frame) != 256 {
			t.Errorf("frame %d: expected 256 bins, got %d", i, len(frame))
			break
		}
	}
}

func TestSpectrogram_1kHz_peak(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	spec := Spectrogram(wav, 44100)

	if len(spec) == 0 {
		t.Fatal("empty spectrogram")
	}

	// Check that the middle frame has its peak near the 1kHz bin
	mid := spec[len(spec)/2]
	peakBin := 0
	for i, v := range mid {
		if v > mid[peakBin] {
			peakBin = i
		}
	}

	// 1kHz bin at 44100/512 ≈ 86.1 Hz/bin → bin ≈ 11-12
	expectedBin := int(math.Round(1000.0 / (44100.0 / 512.0)))
	if abs(peakBin-expectedBin) > 2 {
		t.Errorf("1kHz spectrogram peak: expected bin ~%d, got %d", expectedBin, peakBin)
	}
}

func TestFindPeaks_count(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	spec := Spectrogram(wav, 44100)

	maxPerFrame := 5
	peaks := FindPeaks(spec, 44100, maxPerFrame)

	if len(peaks) == 0 {
		t.Fatal("no peaks found")
	}

	// Count peaks per frame — must not exceed maxPerFrame
	frameCounts := make(map[int]int)
	for _, p := range peaks {
		frameCounts[p.TimeFrame]++
	}
	for frame, count := range frameCounts {
		if count > maxPerFrame {
			t.Errorf("frame %d: expected <= %d peaks, got %d", frame, maxPerFrame, count)
		}
	}
}

func TestFindPeaks_freqRange(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	spec := Spectrogram(wav, 44100)
	peaks := FindPeaks(spec, 44100, 5)

	// All peaks must be within 0–5000 Hz
	// At 44100 Hz with 512-point FFT: bin i → freq = i * (44100/512)
	maxBin := int(math.Floor(5000.0 / (44100.0 / 512.0)))
	for _, p := range peaks {
		if p.FreqBin > maxBin {
			t.Errorf("peak at bin %d exceeds 5000 Hz (max bin %d)", p.FreqBin, maxBin)
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
