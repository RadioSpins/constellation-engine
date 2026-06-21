package constellation

import (
	"encoding/binary"
	"fmt"
	"sort"
)

const wavHeaderBytes = 44

// Hash is a single constellation fingerprint entry.
// Bytes is the 8-byte spectral key. In the legacy 2-peak landmark it is
// (f1 uint16, f2 uint16, delta_t uint16, padding uint16) with the last two bytes
// always zero. In triplet (3-peak) mode the two formerly-zero padding bytes carry
// a quantized third target: byte 6 = low byte of f3, byte 7 = the second time
// delta (P3.t - P2.t) clamped to a byte. AnchorFrame is the absolute time frame of
// anchor peak P1, used for time-offset alignment.
type Hash struct {
	Bytes       []byte
	AnchorFrame int
}

// PairHashes creates constellation hash pairs from a list of spectral peaks.
// For each anchor peak P1, it finds candidate P2s in [P1.t+1, P1.t+targetZoneFrames],
// keeps the top fanOut by magnitude, and emits one Hash per pair carrying the anchor's
// absolute time frame for later time-offset alignment. It is the legacy entrypoint:
// it delegates to hashPeaks with the zero config (2-peak, padding zero).
func PairHashes(peaks []Peak, targetZoneFrames, fanOut int) []Hash {
	return hashPeaks(peaks, targetZoneFrames, fanOut, peakConfig{})
}

// hashPeaks builds constellation hashes from time-ordered peaks according to cfg.
// With the zero (default) config it is byte-for-byte identical to the legacy
// PairHashes: a 2-peak (anchor + 1 target) landmark with the trailing two padding
// bytes zero.
//
// When cfg.triplet is set it forms a 3-peak (anchor + 2 targets) landmark: for each
// anchor/target pair (P1, P2) it locates a third peak P3 after P2 (within
// targetZoneFrames of P2) and packs P3 into the otherwise-zero padding bytes,
// raising the per-hash entropy to cut cross-song collisions as the catalog grows.
// When no P3 exists for a pair (a short or sparse clip), it falls back to the
// 2-peak landmark for that pair — the dual-tier degradation path.
func hashPeaks(peaks []Peak, targetZoneFrames, fanOut int, cfg peakConfig) []Hash {
	var hashes []Hash
	for i, p1 := range peaks {
		candidates := targetsInZone(peaks[i+1:], p1.TimeFrame, targetZoneFrames, fanOut)
		for ci, p2 := range candidates {
			dt := p2.TimeFrame - p1.TimeFrame
			b := make([]byte, 8)
			binary.LittleEndian.PutUint16(b[0:2], uint16(p1.FreqBin))
			binary.LittleEndian.PutUint16(b[2:4], uint16(p2.FreqBin))
			binary.LittleEndian.PutUint16(b[4:6], uint16(dt))
			if cfg.triplet {
				// Find the first peak after this P2 within the target zone of P2 to
				// serve as P3. Prefer the next candidate already in this anchor's fan
				// (cheap and in-zone); otherwise scan forward in the global sequence.
				if p3, ok := thirdPeak(candidates, ci, peaks, i, p2, targetZoneFrames); ok {
					b[6] = byte(p3.FreqBin & 0xFF)
					dt2 := p3.TimeFrame - p2.TimeFrame
					if dt2 > 0xFF {
						dt2 = 0xFF
					}
					b[7] = byte(dt2)
				}
			}
			hashes = append(hashes, Hash{Bytes: b, AnchorFrame: p1.TimeFrame})
		}
	}
	return hashes
}

// targetsInZone returns up to fanOut target peaks that follow anchorTime within
// [anchorTime+1, anchorTime+targetZoneFrames], keeping the highest-magnitude ones.
// rest must be the peaks following the anchor in the time-ordered sequence.
func targetsInZone(rest []Peak, anchorTime, targetZoneFrames, fanOut int) []Peak {
	var candidates []Peak
	for _, p := range rest {
		dt := p.TimeFrame - anchorTime
		if dt < 1 {
			continue
		}
		if dt > targetZoneFrames {
			break
		}
		candidates = append(candidates, p)
	}
	if len(candidates) > fanOut {
		sort.Slice(candidates, func(a, b int) bool {
			return candidates[a].Magnitude > candidates[b].Magnitude
		})
		candidates = candidates[:fanOut]
	}
	return candidates
}

// thirdPeak picks P3 for a triplet: the next fanned candidate after P2 if it lies
// within targetZoneFrames of P2, else the first peak after P2 in the global
// sequence within that zone. Returns ok=false when none is available (the pair
// degrades to a 2-peak hash). anchorIdx is the anchor's index in peaks; ci is P2's
// index within candidates.
func thirdPeak(candidates []Peak, ci int, peaks []Peak, anchorIdx int, p2 Peak, targetZoneFrames int) (Peak, bool) {
	// Cheap path: the next candidate in the same fan, if it is strictly after P2
	// and within P2's target zone.
	if ci+1 < len(candidates) {
		c := candidates[ci+1]
		dt := c.TimeFrame - p2.TimeFrame
		if dt >= 1 && dt <= targetZoneFrames {
			return c, true
		}
	}
	// Fallback: scan the global sequence after the anchor for the first peak in P2's
	// target zone.
	for _, p := range peaks[anchorIdx+1:] {
		dt := p.TimeFrame - p2.TimeFrame
		if dt < 1 {
			continue
		}
		if dt > targetZoneFrames {
			break
		}
		return p, true
	}
	return Peak{}, false
}

// ExtractHashes produces constellation-map hashes from raw WAV data.
// It strips the 44-byte WAV header, computes a Hann-windowed FFT spectrogram,
// extracts spectral peaks, and creates hash pairs from nearby peaks.
// Each Hash carries its anchor peak's absolute time frame for alignment.
func ExtractHashes(wavData []byte) ([]Hash, error) {
	if len(wavData) == 0 {
		return nil, fmt.Errorf("empty audio data")
	}
	if len(wavData) <= wavHeaderBytes {
		return nil, fmt.Errorf("audio too short for constellation analysis")
	}

	spec := Spectrogram(wavData, sampleRate)
	if len(spec) == 0 {
		return nil, fmt.Errorf("spectrogram produced no frames")
	}

	// Resolve the algorithm knobs from the environment. The zero (default) config
	// reproduces the legacy top-N peak picker and 2-peak hashing exactly, so the
	// production fingerprint is byte-for-byte unchanged until a flag is set.
	cfg := peakConfigFromEnv()

	// 3 peaks per frame, pair with next 10 frames, max 5 pairs per anchor.
	// For a 10s capture at 44100 Hz: ~1720 frames × 3 peaks × 5 pairs ≈ 25K hashes.
	peaks := findPeaksConfig(spec, sampleRate, 3, cfg)
	if len(peaks) == 0 {
		// Honesty over coverage (#5): a clip that yields no peaks (e.g. silence under
		// the amplitude floor) reports no data rather than a synthesized match.
		return nil, fmt.Errorf("no spectral peaks found")
	}

	return hashPeaks(peaks, 10, 5, cfg), nil
}
