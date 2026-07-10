package constellation

import (
	"fmt"
	"math"
	"testing"
)

// mockStore implements Store for testing.
type mockStore struct {
	// hits maps each query hash key (string(bytes)) to a list of (songID, dbOffset) pairs.
	hits map[string][]struct {
		songID   string
		dbOffset int
	}
	insertedCount  int
	deletedSongIDs []string
	insertErr      error
	histogramErr   error
	deleteErr      error
}

func (m *mockStore) InsertHashes(hashes []Hash, songID string) error {
	if m.insertErr != nil {
		return m.insertErr
	}
	m.insertedCount += len(hashes)
	return nil
}

func (m *mockStore) BuildHistogram(hashes []Hash) (map[SongDelta]int, error) {
	if m.histogramErr != nil {
		return nil, m.histogramErr
	}
	hist := make(map[SongDelta]int)
	for _, h := range hashes {
		key := string(h.Bytes)
		for _, entry := range m.hits[key] {
			delta := entry.dbOffset - h.AnchorFrame
			hist[SongDelta{SongID: entry.songID, Delta: delta}]++
		}
	}
	return hist, nil
}

func (m *mockStore) DeleteHashes(songID string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	m.deletedSongIDs = append(m.deletedSongIDs, songID)
	return nil
}

// alignedMockStore creates a mockStore where all query hashes from the given
// audio align at a fixed reference offset, producing high time-offset confidence.
func alignedMockStore(hashes []Hash, songID string, refOffset int) *mockStore {
	hits := make(map[string][]struct {
		songID   string
		dbOffset int
	})
	for _, h := range hashes {
		key := string(h.Bytes)
		// DBOffset = QueryOffset + refOffset → deltaT = refOffset for all hits
		hits[key] = append(hits[key], struct {
			songID   string
			dbOffset int
		}{
			songID:   songID,
			dbOffset: h.AnchorFrame + refOffset,
		})
	}
	return &mockStore{hits: hits}
}

func TestMatch_confidence(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)

	hashes, err := ExtractHashes(wav)
	if err != nil || len(hashes) == 0 {
		t.Fatalf("ExtractHashes failed or empty: %v", err)
	}

	store := alignedMockStore(hashes, "song-abc", 100)

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected a match result, got nil")
	}
	if result.SongID != "song-abc" {
		t.Errorf("expected song-abc, got %s", result.SongID)
	}
	if result.Confidence <= 0 {
		t.Errorf("expected positive confidence, got %f", result.Confidence)
	}
	if result.Confidence > 1.0 {
		t.Errorf("confidence > 1.0 should be impossible with alignment: %f", result.Confidence)
	}
}

func TestMatch_noHits(t *testing.T) {
	// A real tone produces spectral peaks under the new default (silence would emit
	// none — the honesty-over-coverage contract). With an empty store there are no
	// histogram hits, which is the no-match path under test: Match returns (nil, nil).
	data := generateSineWAV(1000, 1.0, 44100)
	store := &mockStore{hits: map[string][]struct {
		songID   string
		dbOffset int
	}{}}

	result, err := Match(store, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Fatalf("expected nil result for no hits, got %+v", result)
	}
}

func TestMatch_belowThreshold(t *testing.T) {
	data := make([]byte, 100000)

	hashes, _ := ExtractHashes(data)
	if len(hashes) == 0 {
		t.Skip("no hashes extracted from data")
	}

	// Only the first hash matches, at a single deltaT — confidence will be tiny.
	hits := map[string][]struct {
		songID   string
		dbOffset int
	}{}
	firstKey := string(hashes[0].Bytes)
	hits[firstKey] = []struct {
		songID   string
		dbOffset int
	}{{"song-xyz", hashes[0].AnchorFrame + 5}}

	store := &mockStore{hits: hits}
	result, err := Match(store, data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Fatalf("expected nil result for low confidence, got %+v", result)
	}
}

func TestMatchAtThresholdReturnsCandidateBelowLegacyFloor(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	hashes, err := ExtractHashes(wav)
	if err != nil || len(hashes) < 8 {
		t.Fatalf("ExtractHashes: hashes=%d err=%v", len(hashes), err)
	}

	matched := max(1, int(float64(len(hashes))*0.15))
	store := alignedMockStore(hashes[:matched], "song-low-positive", 100)

	result, err := MatchAtThreshold(store, wav, 0.12)
	if err != nil {
		t.Fatalf("MatchAtThreshold: %v", err)
	}
	if result == nil {
		t.Fatal("expected the 0.12 policy to surface a sub-0.20 candidate")
	}
	if result.Confidence < 0.12 || result.Confidence >= 0.20 {
		t.Fatalf("confidence=%f, want [0.12,0.20)", result.Confidence)
	}

	legacy, err := Match(store, wav)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if legacy != nil {
		t.Fatalf("legacy Match must retain the 0.20 default, got %+v", legacy)
	}
}

func TestMatchAtThresholdRejectsInvalidThreshold(t *testing.T) {
	for _, threshold := range []float64{-0.01, 0, 1.01, math.NaN(), math.Inf(1)} {
		_, err := MatchAtThreshold(&mockStore{}, generateSineWAV(1000, 1, 44100), threshold)
		if err == nil {
			t.Fatalf("threshold %v: expected validation error", threshold)
		}
	}
}

func TestMatch_emptyData(t *testing.T) {
	store := &mockStore{}
	_, err := Match(store, nil)
	if err == nil {
		t.Fatal("expected error for empty data")
	}
}

func TestMatch_buildHistogramError(t *testing.T) {
	data := make([]byte, 8192)
	store := &mockStore{
		histogramErr: fmt.Errorf("db connection lost"),
	}

	_, err := Match(store, data)
	if err == nil {
		t.Fatal("expected error when BuildHistogram fails")
	}
}

func TestMatchRaw_returnsResultBelowThreshold(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)

	hashes, err := ExtractHashes(wav)
	if err != nil || len(hashes) == 0 {
		t.Fatalf("ExtractHashes failed or empty: %v", err)
	}

	// Only 1 hash aligns → confidence = 1/len(hashes), well below minConfidence.
	hits := map[string][]struct {
		songID   string
		dbOffset int
	}{}
	firstKey := string(hashes[0].Bytes)
	hits[firstKey] = []struct {
		songID   string
		dbOffset int
	}{{"song-raw", hashes[0].AnchorFrame + 99}}
	store := &mockStore{hits: hits}

	result, err := MatchRaw(store, wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("MatchRaw should return a result even below threshold")
	}
	if result.Confidence >= minConfidence {
		t.Errorf("expected confidence below minConfidence=%f, got %f", minConfidence, result.Confidence)
	}
}

func TestIndexSong_idempotent(t *testing.T) {
	data := make([]byte, 8192)
	for i := range data {
		data[i] = byte(i % 256)
	}

	store := &mockStore{hits: map[string][]struct {
		songID   string
		dbOffset int
	}{}}

	n1, err := IndexSong(store, "song-123", data)
	if err != nil {
		t.Fatalf("first index: %v", err)
	}
	if n1 == 0 {
		t.Fatal("expected non-zero hash count")
	}

	n2, err := IndexSong(store, "song-123", data)
	if err != nil {
		t.Fatalf("second index: %v", err)
	}
	if n1 != n2 {
		t.Errorf("hash counts differ: %d vs %d", n1, n2)
	}

	if len(store.deletedSongIDs) != 2 {
		t.Errorf("expected 2 delete calls, got %d", len(store.deletedSongIDs))
	}
}

func TestIndexSong_emptyData(t *testing.T) {
	store := &mockStore{}
	_, err := IndexSong(store, "song-123", nil)
	if err == nil {
		t.Fatal("expected error for empty data")
	}
}

func TestIndexSong_insertError(t *testing.T) {
	data := make([]byte, 8192)
	store := &mockStore{insertErr: fmt.Errorf("disk full")}

	_, err := IndexSong(store, "song-123", data)
	if err == nil {
		t.Fatal("expected error when insert fails")
	}
}

func TestIndexSong_deleteError(t *testing.T) {
	data := make([]byte, 8192)
	store := &mockStore{deleteErr: fmt.Errorf("locked")}

	_, err := IndexSong(store, "song-123", data)
	if err == nil {
		t.Fatal("expected error when delete fails")
	}
}
