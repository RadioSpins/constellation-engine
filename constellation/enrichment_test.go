package constellation

import (
	"math"
	"testing"
)

// histogramStore is a test Store that returns a fixed, hand-built histogram,
// letting tests control the exact bucket shape independent of audio extraction.
type histogramStore struct {
	hist map[SongDelta]int
}

func (h *histogramStore) InsertHashes(_ []Hash, _ string) error { return nil }
func (h *histogramStore) DeleteHashes(_ string) error           { return nil }
func (h *histogramStore) BuildHistogram(_ []Hash) (map[SongDelta]int, error) {
	out := make(map[SongDelta]int, len(h.hist))
	for k, v := range h.hist {
		out[k] = v
	}
	return out, nil
}

// wavOfHashCount returns WAV bytes whose ExtractHashes yields at least n hashes,
// so confidence ratios in tests are over a known denominator floor.
func tinyWAV(t *testing.T) ([]byte, int) {
	t.Helper()
	wav := generateSineWAV(440, 3.0, 44100)
	hashes, err := ExtractHashes(wav)
	if err != nil || len(hashes) == 0 {
		t.Fatalf("ExtractHashes failed or empty: %v", err)
	}
	return wav, len(hashes)
}

func TestMatch_enrichmentFields_populated(t *testing.T) {
	wav, n := tinyWAV(t)

	// Winning song "win": bucket at delta=10 dominant, delta=20 second, plus another song.
	store := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}:   n,     // best bucket
		{SongID: "win", Delta: 20}:   n / 4, // second-best bucket (same song)
		{SongID: "win", Delta: 21}:   n / 8, // third bucket (same song)
		{SongID: "other", Delta: 99}: 2,     // unrelated song
	}}

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected a match, got nil")
	}
	if result.SongID != "win" {
		t.Fatalf("expected winning song 'win', got %q", result.SongID)
	}
	if result.BestBucketCount != n {
		t.Errorf("BestBucketCount: expected %d, got %d", n, result.BestBucketCount)
	}
	if result.SecondBestCount != n/4 {
		t.Errorf("SecondBestCount: expected %d, got %d", n/4, result.SecondBestCount)
	}
	// TotalAlignedHits sums only the winning song's buckets, not 'other'.
	wantTotal := n + n/4 + n/8
	if result.TotalAlignedHits != wantTotal {
		t.Errorf("TotalAlignedHits: expected %d, got %d", wantTotal, result.TotalAlignedHits)
	}
}

// TestMatch_confidenceRegression_identical proves the enrichment does not change
// the Confidence value: it must equal the historical bestCount/len(hashes) ratio
// byte-for-byte for the same input.
func TestMatch_confidenceRegression_identical(t *testing.T) {
	wav, n := tinyWAV(t)

	best := n / 2
	store := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}:   best,
		{SongID: "win", Delta: 20}:   3,
		{SongID: "other", Delta: 99}: 1,
	}}

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected a match, got nil")
	}
	want := float64(best) / float64(n)
	if result.Confidence != want {
		t.Errorf("Confidence changed: expected %v (bestCount/len), got %v", want, result.Confidence)
	}
}

// TestMatch_deltaSpread_diffuseVsSharp proves DeltaSpread distinguishes a sharp
// single-delta peak (spread 0) from a diffuse smear of deltas (spread > 0) even
// when the best-bucket count is the same.
func TestMatch_deltaSpread_diffuseVsSharp(t *testing.T) {
	wav, n := tinyWAV(t)
	best := n / 2

	sharp := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}: best,
	}}
	diffuse := &histogramStore{hist: map[SongDelta]int{
		{SongID: "win", Delta: 10}: best,
		{SongID: "win", Delta: 40}: best, // far-apart deltas → wide spread
	}}

	sharpRes, err := Match(sharp, wav)
	if err != nil || sharpRes == nil {
		t.Fatalf("sharp match failed: %v", err)
	}
	diffuseRes, err := Match(diffuse, wav)
	if err != nil || diffuseRes == nil {
		t.Fatalf("diffuse match failed: %v", err)
	}
	if sharpRes.DeltaSpread != 0 {
		t.Errorf("single-delta histogram should have zero spread, got %v", sharpRes.DeltaSpread)
	}
	if diffuseRes.DeltaSpread <= sharpRes.DeltaSpread {
		t.Errorf("diffuse spread (%v) must exceed sharp spread (%v)", diffuseRes.DeltaSpread, sharpRes.DeltaSpread)
	}
	if math.IsNaN(diffuseRes.DeltaSpread) {
		t.Error("DeltaSpread must not be NaN")
	}
}
