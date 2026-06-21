package constellation

import (
	"testing"
)

// spyCoverageStore counts how many times BucketAnchorFrames is invoked, so tests
// can prove coverage work is skipped when the coverage gate is disabled.
type spyCoverageStore struct {
	histogramStore
	calls  int
	frames []int
}

func (s *spyCoverageStore) BucketAnchorFrames(_ []Hash, _ SongDelta) ([]int, error) {
	s.calls++
	return s.frames, nil
}

// TestCoverage_notComputed_whenGateDisabled proves the engine does NOT pay the
// extra BucketAnchorFrames DB pass on a plain Match when the coverage gate is off.
func TestCoverage_notComputed_whenGateDisabled(t *testing.T) {
	wav, n := tinyWAV(t)
	store := &spyCoverageStore{
		histogramStore: histogramStore{hist: map[SongDelta]int{
			{SongID: "win", Delta: 10}: n / 2,
		}},
		frames: []int{0, 1500},
	}

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected a match")
	}
	if store.calls != 0 {
		t.Errorf("coverage gate disabled: BucketAnchorFrames must NOT be called, was called %d times", store.calls)
	}
	if result.CoverageFrames != 0 {
		t.Errorf("CoverageFrames should be 0 when not computed, got %d", result.CoverageFrames)
	}
}

// TestCoverage_computed_whenGateEnabled proves coverage IS computed exactly once
// when the coverage gate is set.
func TestCoverage_computed_whenGateEnabled(t *testing.T) {
	wav, n := tinyWAV(t)
	store := &spyCoverageStore{
		histogramStore: histogramStore{hist: map[SongDelta]int{
			{SongID: "win", Delta: 10}: n / 2,
		}},
		frames: []int{0, 1500},
	}

	gateEnv(t, map[string]string{envMinCoverageFrames: "1378"})

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected a match (span 1500 >= 1378 floor)")
	}
	if store.calls != 1 {
		t.Errorf("coverage gate enabled: BucketAnchorFrames must be called once, was called %d times", store.calls)
	}
	if result.CoverageFrames != 1500 {
		t.Errorf("expected CoverageFrames=1500, got %d", result.CoverageFrames)
	}
}

// TestMatchRaw_neverComputesCoverage proves MatchRaw never pays the coverage cost,
// even when the coverage gate env is set (MatchRaw applies no gates).
func TestMatchRaw_neverComputesCoverage(t *testing.T) {
	wav, n := tinyWAV(t)
	store := &spyCoverageStore{
		histogramStore: histogramStore{hist: map[SongDelta]int{
			{SongID: "win", Delta: 10}: n / 2,
		}},
		frames: []int{0, 1500},
	}

	gateEnv(t, map[string]string{envMinCoverageFrames: "1378"})

	result, err := MatchRaw(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("MatchRaw should return a result")
	}
	if store.calls != 0 {
		t.Errorf("MatchRaw must never compute coverage, BucketAnchorFrames called %d times", store.calls)
	}
}

// TestMatchRaw_bypassesGates proves an enabled gate that would reject under Match
// does NOT reject under MatchRaw: same input, Match==nil, MatchRaw!=nil.
func TestMatchRaw_bypassesGates(t *testing.T) {
	wav, n := tinyWAV(t)
	best := int(float64(n)*minConfidence) + 1
	store := sharpStore(best)

	// Aligned-hash floor set far above the actual count → Match rejects.
	gateEnv(t, map[string]string{envMinAlignedHashes: itoa(best + 100000)})

	matched, err := Match(store, wav)
	if err != nil {
		t.Fatalf("Match error: %v", err)
	}
	if matched != nil {
		t.Fatalf("Match must be rejected by the aligned-hash floor, got %+v", matched)
	}

	raw, err := MatchRaw(store, wav)
	if err != nil {
		t.Fatalf("MatchRaw error: %v", err)
	}
	if raw == nil {
		t.Error("MatchRaw must bypass gates and still return the result")
	}
}

// TestAnalyzeHistogram_tiebreak_lowestDelta proves that on equal bucket counts the
// winning Δ is deterministic: the lowest Δ wins (so CoverageFrames is stable).
func TestAnalyzeHistogram_tiebreak_lowestDelta(t *testing.T) {
	const hashCount = 100
	tie := 40
	hist := map[SongDelta]int{
		{SongID: "win", Delta: 70}: tie,
		{SongID: "win", Delta: 10}: tie, // same count, lower delta → must win
		{SongID: "win", Delta: 30}: tie,
	}

	// Run many times; map iteration order is randomized, so a non-deterministic
	// implementation would eventually pick a non-minimal delta.
	for i := 0; i < 200; i++ {
		a := analyzeHistogram(hist, hashCount)
		if a.bestDelta != 10 {
			t.Fatalf("tiebreak must pick lowest delta 10, got %d on iter %d", a.bestDelta, i)
		}
	}
}
