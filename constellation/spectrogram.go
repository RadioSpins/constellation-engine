package constellation

import (
	"math"
	"math/cmplx"
	"sort"
)

const (
	fftSize    = 512 // samples per FFT frame (must be power of 2)
	hopSize    = 256 // hop between frames (50% overlap)
	maxFreqHz  = 5000
	sampleRate = 44100
)

// Peak represents a spectral peak at a specific time frame and frequency bin.
type Peak struct {
	TimeFrame int
	FreqBin   int
	Magnitude float64
}

// HannWindow returns n-point Hann window coefficients.
func HannWindow(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(n-1)))
	}
	return w
}

// FFTMagnitude computes the magnitude spectrum of one windowed frame using
// Cooley-Tukey radix-2 FFT. Input length must be a power of 2.
// Returns the first N/2 magnitude bins (positive frequencies only).
func FFTMagnitude(samples []float64) []float64 {
	n := len(samples)
	c := make([]complex128, n)
	for i, s := range samples {
		c[i] = complex(s, 0)
	}
	fft(c)
	mag := make([]float64, n/2)
	for i := range mag {
		mag[i] = cmplx.Abs(c[i]) / float64(n)
	}
	return mag
}

// fft performs in-place Cooley-Tukey radix-2 DIF FFT.
func fft(x []complex128) {
	n := len(x)
	if n <= 1 {
		return
	}
	// Bit-reversal permutation
	j := 0
	for i := 1; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	// Butterfly stages
	for length := 2; length <= n; length <<= 1 {
		angle := -2 * math.Pi / float64(length)
		wlen := complex(math.Cos(angle), math.Sin(angle))
		for i := 0; i < n; i += length {
			w := complex(1, 0)
			for k := 0; k < length/2; k++ {
				u := x[i+k]
				v := x[i+k+length/2] * w
				x[i+k] = u + v
				x[i+k+length/2] = u - v
				w *= wlen
			}
		}
	}
}

// Spectrogram computes the magnitude spectrogram of a WAV file.
// It strips the 44-byte WAV header, then processes 44100 Hz mono 16-bit PCM
// using a 512-sample Hann-windowed FFT with 256-sample hop (50% overlap).
// Returns a time×freq matrix where each row is one frame's magnitude bins.
func Spectrogram(wavData []byte, sr int) [][]float64 {
	pcm := wavData
	if len(pcm) >= 44 {
		pcm = pcm[44:] // strip WAV header
	}

	hann := HannWindow(fftSize)
	var frames [][]float64

	for offset := 0; offset+fftSize*2 <= len(pcm); offset += hopSize * 2 {
		samples := make([]float64, fftSize)
		for i := 0; i < fftSize; i++ {
			lo := pcm[offset+i*2]
			hi := pcm[offset+i*2+1]
			s := int16(uint16(lo) | uint16(hi)<<8)
			samples[i] = float64(s) / 32768.0 * hann[i]
		}
		frames = append(frames, FFTMagnitude(samples))
	}

	return frames
}

// FindPeaks extracts the top maxPerFrame spectral peaks per frame, restricted
// to 0–5000 Hz. Returns all peaks across all frames sorted by time. It is the
// legacy entrypoint: it delegates to findPeaksConfig with the zero config, which
// is the unchanged top-N-bins-by-magnitude picker.
func FindPeaks(spec [][]float64, sr int, maxPerFrame int) []Peak {
	return findPeaksConfig(spec, sr, maxPerFrame, peakConfig{})
}

// findPeaksConfig extracts spectral peaks per frame according to cfg. With the
// zero (default) config it is byte-for-byte identical to the legacy FindPeaks:
// every bin in [1, maxBin] is a candidate, sorted descending by magnitude, and the
// top maxPerFrame are kept — even from near-silent frames.
//
// When cfg.localMaxima is set, a bin is a candidate only if it is a true local
// maximum in frequency (strictly greater than both neighbors) AND clears the
// per-frame amplitude floor (cfg.amplitudeFloorFraction × frameMax); the survivors
// are then capped at maxPerFrame by magnitude. A frame whose maximum is itself ~0
// (silence) yields no candidates, so it emits zero peaks rather than a synthesized
// triple of noise. cfg.minFreqHz applies a band-pass low-cut on top of the fixed
// maxFreqHz high cut.
func findPeaksConfig(spec [][]float64, sr int, maxPerFrame int, cfg peakConfig) []Peak {
	binHz := float64(sr) / float64(fftSize)

	// Highest bin index corresponding to maxFreqHz (unchanged high cut).
	maxBin := int(float64(maxFreqHz) / binHz)
	if maxBin >= fftSize/2 {
		maxBin = fftSize/2 - 1
	}

	// Lowest bin index. Legacy starts at bin 1 (only DC excluded). A positive
	// minFreqHz raises the floor (band-pass low-cut); bins below it are dropped.
	minBin := 1
	if cfg.minFreqHz > 0 {
		minBin = int(math.Ceil(cfg.minFreqHz / binHz))
		if minBin < 1 {
			minBin = 1
		}
	}

	var all []Peak
	for t, frame := range spec {
		candidates := frameCandidates(frame, t, minBin, maxBin, cfg)
		// Sort descending by magnitude, cap at maxPerFrame.
		sort.Slice(candidates, func(i, j int) bool {
			return candidates[i].Magnitude > candidates[j].Magnitude
		})
		limit := maxPerFrame
		if limit > len(candidates) {
			limit = len(candidates)
		}
		all = append(all, candidates[:limit]...)
	}
	return all
}

// frameCandidates returns the peak candidates for one frame in [minBin, maxBin].
// Legacy (cfg.localMaxima false): every bin is a candidate. Local-maxima: only
// bins strictly greater than both frequency neighbors that also clear the amplitude
// floor. A floor of 0 means no floor (every local maximum qualifies).
func frameCandidates(frame []float64, t, minBin, maxBin int, cfg peakConfig) []Peak {
	candidates := make([]Peak, 0, maxBin-minBin+1)
	if !cfg.localMaxima {
		for bin := minBin; bin <= maxBin; bin++ {
			candidates = append(candidates, Peak{TimeFrame: t, FreqBin: bin, Magnitude: frame[bin]})
		}
		return candidates
	}

	// Per-frame amplitude floor: a fraction of the frame's peak magnitude in band.
	var frameMax float64
	for bin := minBin; bin <= maxBin; bin++ {
		if frame[bin] > frameMax {
			frameMax = frame[bin]
		}
	}
	floor := cfg.amplitudeFloorFraction * frameMax

	for bin := minBin; bin <= maxBin; bin++ {
		mag := frame[bin]
		if mag <= floor {
			continue
		}
		// True local maximum in frequency: strictly greater than both neighbors.
		// Bins at the band edges compare only against the neighbor that exists.
		if bin > minBin && frame[bin-1] >= mag {
			continue
		}
		if bin < maxBin && frame[bin+1] > mag {
			continue
		}
		candidates = append(candidates, Peak{TimeFrame: t, FreqBin: bin, Magnitude: mag})
	}
	return candidates
}
