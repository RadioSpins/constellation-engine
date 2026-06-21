package constellation

import (
	"strconv"
	"testing"
)

func itoa(n int) string {
	return strconv.Itoa(n)
}

func ftoa(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// gateEnv sets the given env vars for the duration of the test, restoring prior
// values on cleanup, so gate-enabled tests do not leak into others.
func gateEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

// sharpStore returns a histogram with a single dominant bucket (sharp peak).
func sharpStore(best int) *histogramStore {
	return &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}: best,
	}}
}

func TestGates_disabledByDefault_noRejection(t *testing.T) {
	wav, n := tinyWAV(t)
	// A pathologically weak-but-above-floor match: a low absolute count, no second
	// bucket, that would fail every gate if any were enabled.
	best := int(float64(n)*minConfidence) + 1
	store := sharpStore(best)

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("with all gates disabled (default env), a match above minConfidence must NOT be gated out")
	}
}

func TestGate_minAlignedHashes_rejectsBelowFloor(t *testing.T) {
	wav, n := tinyWAV(t)
	best := int(float64(n)*minConfidence) + 1 // clears confidence
	store := sharpStore(best)

	// Floor set just above the actual best-bucket count → must reject.
	gateEnv(t, map[string]string{envMinAlignedHashes: itoa(best + 1)})

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Errorf("aligned-hash floor should reject a below-floor match, got %+v", result)
	}
}

func TestGate_minAlignedHashes_passesAtFloor(t *testing.T) {
	wav, n := tinyWAV(t)
	best := int(float64(n)*minConfidence) + 1
	store := sharpStore(best)

	gateEnv(t, map[string]string{envMinAlignedHashes: itoa(best)}) // floor == count

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Error("a match exactly at the aligned-hash floor must pass")
	}
}

// TestGate_sharpness_diffuseVsSharp_sameRatio is the headline acceptance test:
// two clips with the SAME confidence ratio but different histogram shape must get
// DIFFERENT verdicts once the sharpness gate is enabled.
func TestGate_sharpness_diffuseVsSharp_sameRatio(t *testing.T) {
	wav, n := tinyWAV(t)
	best := n / 2 // identical numerator → identical Confidence for both stores

	// Sharp: one dominant bucket, no runner-up.
	sharp := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}: best,
	}}
	// Diffuse: same best count, but a near-equal runner-up bucket → low dominance margin.
	diffuse := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}: best,
		{SongID: "win", Delta: 80}: best - 1,
	}}

	// Confirm equal Confidence with gates off first.
	sBase, _ := Match(sharp, wav)
	dBase, _ := Match(diffuse, wav)
	if sBase == nil || dBase == nil {
		t.Fatal("baseline matches must both succeed")
	}
	if sBase.Confidence != dBase.Confidence {
		t.Fatalf("test premise broken: confidences differ (%v vs %v)", sBase.Confidence, dBase.Confidence)
	}

	// Enable the sharpness gate: require best/second-best >= 4x.
	gateEnv(t, map[string]string{envMinSharpnessMargin: "4.0"})

	sharpRes, err := Match(sharp, wav)
	if err != nil {
		t.Fatalf("sharp match error: %v", err)
	}
	diffuseRes, err := Match(diffuse, wav)
	if err != nil {
		t.Fatalf("diffuse match error: %v", err)
	}
	if sharpRes == nil {
		t.Error("sharp histogram (no runner-up) must PASS the sharpness gate")
	}
	if diffuseRes != nil {
		t.Errorf("diffuse histogram (near-equal runner-up, same ratio) must be REJECTED, got %+v", diffuseRes)
	}
}

func TestGate_maxDeltaSpread_rejectsDiffuse(t *testing.T) {
	wav, n := tinyWAV(t)
	best := n / 2

	// Wide spread: two equal buckets far apart in delta.
	diffuse := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}:  best,
		{SongID: "win", Delta: 200}: best,
	}}

	res := mustMatch(t, diffuse, wav)
	spread := res.DeltaSpread

	// Ceiling just below the measured spread → reject.
	gateEnv(t, map[string]string{envMaxDeltaSpread: ftoa(spread * 0.5)})
	gated, err := Match(diffuse, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gated != nil {
		t.Errorf("delta-spread ceiling should reject a diffuse match (spread %v), got %+v", spread, gated)
	}
}

func TestGate_minCoverageFrames_rejectsClustered(t *testing.T) {
	wav := generateSineWAV(440, 3.0, 44100)
	hashes, _ := ExtractHashes(wav)
	if len(hashes) == 0 {
		t.Fatal("no hashes")
	}

	// Coverage store reports a tiny anchor-frame span (clustered at one instant).
	store := &coverageMockStore{
		histogramStore: histogramStore{hist: map[SongDelta]int{
			{SongID: "win", Delta: 10}: len(hashes) / 2,
		}},
		bucketFrames: []int{100, 105}, // span = 5 frames ≈ 29 ms
	}

	gateEnv(t, map[string]string{envMinCoverageFrames: "1378"}) // ~8 s floor

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Errorf("coverage gate should reject a clip clustered in 5 frames, got %+v", result)
	}
}

func TestGate_minCoverageFrames_passesWideSpan(t *testing.T) {
	wav := generateSineWAV(440, 3.0, 44100)
	hashes, _ := ExtractHashes(wav)
	if len(hashes) == 0 {
		t.Fatal("no hashes")
	}

	store := &coverageMockStore{
		histogramStore: histogramStore{hist: map[SongDelta]int{
			{SongID: "win", Delta: 10}: len(hashes) / 2,
		}},
		bucketFrames: []int{0, 1500}, // span 1500 ≥ 1378 floor
	}
	gateEnv(t, map[string]string{envMinCoverageFrames: "1378"})

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Error("a wide-coverage match must pass the coverage gate")
	}
	if result.CoverageFrames != 1500 {
		t.Errorf("CoverageFrames: expected 1500, got %d", result.CoverageFrames)
	}
}

// coverageMockStore augments histogramStore with the optional CoverageStore
// capability, returning a fixed anchor-frame slice for the winning bucket.
type coverageMockStore struct {
	histogramStore
	bucketFrames []int
}

func (c *coverageMockStore) BucketAnchorFrames(_ []Hash, _ SongDelta) ([]int, error) {
	return c.bucketFrames, nil
}

func mustMatch(t *testing.T, store Store, wav []byte) *MatchResult {
	t.Helper()
	r, err := Match(store, wav)
	if err != nil {
		t.Fatalf("Match error: %v", err)
	}
	if r == nil {
		t.Fatal("expected a match, got nil")
	}
	return r
}
