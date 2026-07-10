package constellation

import (
	"fmt"
	"math"
)

const minConfidence = 0.2

// MatchResult holds the best match returned by the constellation algorithm.
//
// Confidence is the historical pure ratio bestCount/len(queryHashes) and is the
// single value existing callers depend on; it is never altered by the enrichment
// fields below. The remaining fields surface the shape of the offset histogram the
// matcher already computes, so callers can apply false-positive quality gates and
// log alignment statistics for offline analysis.
type MatchResult struct {
	SongID     string
	Confidence float64
	// BestBucketCount is the absolute aligned-hit count in the winning (songID, Δ)
	// bucket — i.e. the raw numerator behind Confidence.
	BestBucketCount int
	// SecondBestCount is the count in the second-highest bucket overall, used for a
	// dominance/margin test (a sharp peak dwarfs its runner-up; a diffuse smear does not).
	SecondBestCount int
	// TotalAlignedHits sums the counts across all Δ buckets belonging to the winning
	// song, regardless of alignment.
	TotalAlignedHits int
	// DeltaSpread is the count-weighted standard deviation of the winning song's
	// matching deltas. A single sharp peak yields 0; a diffuse smear of coincidental
	// collisions across many offsets yields a large value.
	DeltaSpread float64
	// CoverageFrames is the span (max-min AnchorFrame) of the query hits that landed
	// in the winning bucket, in spectrogram frames. It measures whether the match
	// spans a meaningful slice of the clip or clusters at one instant. It is 0 when
	// the backing store does not expose per-bucket anchor frames (CoverageStore).
	CoverageFrames int
}

// SongDelta is the histogram key: a song ID plus the time-offset delta
// (DBOffset - QueryOffset) that measures temporal alignment.
type SongDelta struct {
	SongID string
	Delta  int
}

// Store defines the interface for fingerprint hash persistence.
type Store interface {
	InsertHashes(hashes []Hash, songID string) error
	// BuildHistogram queries the DB for hashes matching the given query hashes
	// and returns a map from (songID, deltaT) to hit count.
	// deltaT = DBOffset - QueryOffset for each matching (DB row, query hash) pair.
	// The map is nil only on error; an empty map (no matches) is valid.
	BuildHistogram(hashes []Hash) (map[SongDelta]int, error)
	DeleteHashes(songID string) error
}

// CoverageStore is an optional capability a Store may implement to expose the
// query AnchorFrames behind each (songID, Δ) bucket, enabling temporal-coverage
// analysis. Stores that do not implement it leave CoverageFrames at 0 and the
// coverage gate degrades to a no-op.
type CoverageStore interface {
	// BucketAnchorFrames returns, for the given winning bucket, the query
	// AnchorFrames of the hits that fell into it. The slice may be empty.
	BucketAnchorFrames(hashes []Hash, bucket SongDelta) ([]int, error)
}

// Match queries the store for the best-matching song given raw PCM data.
// Uses time-offset alignment: counts hits where (DBOffset - QueryOffset) is
// consistent across matches, eliminating same-genre false positives.
// Returns nil (no error) when no song clears the confidence threshold or when an
// enabled false-positive gate rejects the candidate.
func Match(store Store, wavData []byte) (*MatchResult, error) {
	return MatchAtThreshold(store, wavData, minConfidence)
}

// MatchAtThreshold queries the store for the best-matching song and applies the
// caller-provided confidence threshold before the false-positive gates.
func MatchAtThreshold(store Store, wavData []byte, threshold float64) (*MatchResult, error) {
	if math.IsNaN(threshold) || math.IsInf(threshold, 0) || threshold <= 0 || threshold > 1 {
		return nil, fmt.Errorf("match threshold must be finite and in (0,1]: %v", threshold)
	}

	// Resolve gates once so the coverage cost is only paid when the coverage gate
	// is actually active (see matchInternal).
	gates := gatesFromEnv()

	result, hashCount, err := matchInternal(store, wavData, gates.minCoverageFrames > 0)
	if err != nil || result == nil {
		return nil, err
	}

	if result.Confidence < threshold {
		return nil, nil
	}

	// Engine-level false-positive gates. Each gate is env-tunable and ships
	// DISABLED by default, so live detection behavior is unchanged until the ROC
	// harness sets an operating point. Gates fail honestly toward "no match".
	if rejectedByFalsePositiveGates(result, hashCount, gates) {
		return nil, nil
	}

	return result, nil
}

// MatchRaw runs the same algorithm as Match but returns the best result regardless
// of the confidence threshold and without applying the false-positive gates.
// Useful for debugging live stream scores. It never computes temporal coverage, so
// it never pays the extra BucketAnchorFrames DB pass.
// Returns nil only if no hashes were extracted or no histogram entries were found.
func MatchRaw(store Store, wavData []byte) (*MatchResult, error) {
	result, _, err := matchInternal(store, wavData, false)
	return result, err
}

// matchInternal extracts hashes, builds the offset histogram, picks the winning
// (songID, Δ) bucket, and computes the enrichment statistics in the same pass.
// It applies no thresholds or gates — those are the caller's responsibility — and
// also returns the query hash count so callers can reconstruct the Confidence ratio.
// Temporal coverage is computed only when computeCoverage is true AND the store
// implements CoverageStore, so the extra DB pass is never paid when the coverage
// gate is disabled. A nil result (with nil error) means no extractable audio or no
// histogram hits.
func matchInternal(store Store, wavData []byte, computeCoverage bool) (*MatchResult, int, error) {
	if len(wavData) == 0 {
		return nil, 0, fmt.Errorf("constellation: empty WAV data")
	}

	hashes, err := ExtractHashes(wavData)
	if err != nil {
		return nil, 0, fmt.Errorf("constellation: extract hashes: %w", err)
	}
	if len(hashes) == 0 {
		return nil, 0, nil
	}

	hist, err := store.BuildHistogram(hashes)
	if err != nil {
		return nil, 0, fmt.Errorf("constellation: build histogram: %w", err)
	}
	if len(hist) == 0 {
		return nil, len(hashes), nil
	}

	result := analyzeHistogram(hist, len(hashes))

	// Temporal coverage needs the per-hit anchor frames behind the winning bucket,
	// which the plain histogram has discarded. It re-runs the batched hash-IN query,
	// so it is only worth paying when the coverage gate is active. Skip it otherwise;
	// CoverageFrames then stays 0 (unknown) and no gate consumes it.
	if computeCoverage {
		if cs, ok := store.(CoverageStore); ok {
			frames, ferr := cs.BucketAnchorFrames(hashes, SongDelta{SongID: result.SongID, Delta: result.bestDelta})
			if ferr != nil {
				return nil, len(hashes), fmt.Errorf("constellation: bucket anchor frames: %w", ferr)
			}
			result.CoverageFrames = anchorFrameSpan(frames)
		}
	}

	return result.MatchResult, len(hashes), nil
}

// analyzed bundles the public MatchResult with the internal winning Δ needed for
// the optional coverage lookup.
type analyzed struct {
	*MatchResult
	bestDelta int
}

// analyzeHistogram picks the winning (songID, Δ) bucket and computes the enrichment
// statistics over the same histogram. The winner is the bucket with the highest
// count; ties are broken deterministically by lowest SongID then lowest Δ, so the
// winning bucket (and thus CoverageFrames) is stable across map-iteration order.
// Confidence is unchanged: it is still bestCount/hashCount, and bestCount is the
// maximum count regardless of which equal-count bucket is chosen.
func analyzeHistogram(hist map[SongDelta]int, hashCount int) analyzed {
	var bestSong string
	var bestDelta int
	var bestCount int
	first := true
	for key, count := range hist {
		better := count > bestCount ||
			(count == bestCount && (key.SongID < bestSong ||
				(key.SongID == bestSong && key.Delta < bestDelta)))
		if first || better {
			bestCount = count
			bestSong = key.SongID
			bestDelta = key.Delta
			first = false
		}
	}

	// Second-best bucket overall (excluding the winning bucket), plus the winning
	// song's total hits and count-weighted delta statistics for the spread.
	var secondBest int
	var totalAligned int
	var sumWeightedDelta float64
	var sumWeightedDeltaSq float64
	var weight float64
	for key, count := range hist {
		if key.SongID == bestSong {
			totalAligned += count
			d := float64(key.Delta)
			w := float64(count)
			sumWeightedDelta += w * d
			sumWeightedDeltaSq += w * d * d
			weight += w
		}
		if key.SongID == bestSong && key.Delta == bestDelta {
			continue
		}
		if count > secondBest {
			secondBest = count
		}
	}

	var spread float64
	if weight > 0 {
		mean := sumWeightedDelta / weight
		variance := sumWeightedDeltaSq/weight - mean*mean
		if variance < 0 {
			variance = 0 // guard against tiny negative from float rounding
		}
		spread = math.Sqrt(variance)
	}

	return analyzed{
		MatchResult: &MatchResult{
			SongID:           bestSong,
			Confidence:       float64(bestCount) / float64(hashCount),
			BestBucketCount:  bestCount,
			SecondBestCount:  secondBest,
			TotalAlignedHits: totalAligned,
			DeltaSpread:      spread,
		},
		bestDelta: bestDelta,
	}
}

// anchorFrameSpan returns max-min of the given anchor frames, or 0 when fewer than
// two frames are present (no measurable span).
func anchorFrameSpan(frames []int) int {
	if len(frames) < 2 {
		return 0
	}
	min, max := frames[0], frames[0]
	for _, f := range frames[1:] {
		if f < min {
			min = f
		}
		if f > max {
			max = f
		}
	}
	return max - min
}

// IndexSong extracts constellation hashes from raw PCM data and stores them.
// It is idempotent: existing hashes for the songID are deleted before inserting.
// Returns the number of hashes indexed.
func IndexSong(store Store, songID string, wavData []byte) (int, error) {
	if len(wavData) == 0 {
		return 0, fmt.Errorf("constellation: empty WAV data")
	}

	hashes, err := ExtractHashes(wavData)
	if err != nil {
		return 0, fmt.Errorf("constellation: extract hashes: %w", err)
	}

	if err := store.DeleteHashes(songID); err != nil {
		return 0, fmt.Errorf("constellation: delete existing hashes: %w", err)
	}

	if err := store.InsertHashes(hashes, songID); err != nil {
		return 0, fmt.Errorf("constellation: insert hashes: %w", err)
	}

	return len(hashes), nil
}
