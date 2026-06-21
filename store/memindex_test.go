package store

import (
	"sync"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
)

// loadMemIndex builds a MemIndexStore from a fresh in-memory SQLite DB after the
// given hashes have been inserted, exercising the boot-time load path.
func loadMemIndex(t *testing.T, seed func(*SQLiteStore)) *MemIndexStore {
	t.Helper()
	db := setupTestDB(t)
	seed(NewSQLiteStore(db))
	idx, err := NewMemIndexStore(db)
	if err != nil {
		t.Fatalf("NewMemIndexStore: %v", err)
	}
	return idx
}

func TestMemIndex_implementsStoreAndCoverageStore(t *testing.T) {
	idx := loadMemIndex(t, func(s *SQLiteStore) {})
	var _ constellation.Store = idx
	var _ constellation.CoverageStore = idx
}

func TestMemIndex_buildHistogram_singleSongDeltaZero(t *testing.T) {
	h1 := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 10)
	h2 := makeHash([8]byte{9, 10, 11, 12, 13, 14, 15, 16}, 20)
	h3 := makeHash([8]byte{17, 18, 19, 20, 21, 22, 23, 24}, 30)
	idx := loadMemIndex(t, func(s *SQLiteStore) {
		if err := s.InsertHashes([]constellation.Hash{h1, h2, h3}, "song-A"); err != nil {
			t.Fatalf("insert: %v", err)
		}
	})

	hist, err := idx.BuildHistogram([]constellation.Hash{h1, h2, h3})
	if err != nil {
		t.Fatalf("BuildHistogram: %v", err)
	}
	if len(hist) != 1 {
		t.Errorf("expected 1 bucket (all at deltaT=0), got %d: %v", len(hist), hist)
	}
	expected := constellation.SongDelta{SongID: "song-A", Delta: 0}
	if hist[expected] != 3 {
		t.Errorf("expected bucket {song-A, 0}=3, got %d", hist[expected])
	}
}

func TestMemIndex_buildHistogram_alignmentDelta(t *testing.T) {
	h1 := makeHash([8]byte{1, 1, 1, 1, 1, 1, 1, 1}, 50)
	idx := loadMemIndex(t, func(s *SQLiteStore) {
		if err := s.InsertHashes([]constellation.Hash{h1}, "song-A"); err != nil {
			t.Fatal(err)
		}
	})

	queryHash := constellation.Hash{Bytes: h1.Bytes, AnchorFrame: 10}
	hist, err := idx.BuildHistogram([]constellation.Hash{queryHash})
	if err != nil {
		t.Fatal(err)
	}
	// deltaT = DBOffset(50) - QueryOffset(10) = 40
	expected := constellation.SongDelta{SongID: "song-A", Delta: 40}
	if count := hist[expected]; count != 1 {
		t.Errorf("expected bucket {song-A, 40}=1, got %d (full: %v)", count, hist)
	}
}

func TestMemIndex_buildHistogram_multipleSongs(t *testing.T) {
	shared := makeHash([8]byte{1, 1, 1, 1, 1, 1, 1, 1}, 0)
	onlyA := makeHash([8]byte{2, 2, 2, 2, 2, 2, 2, 2}, 1)
	onlyB := makeHash([8]byte{3, 3, 3, 3, 3, 3, 3, 3}, 2)
	idx := loadMemIndex(t, func(s *SQLiteStore) {
		if err := s.InsertHashes([]constellation.Hash{shared, onlyA}, "song-A"); err != nil {
			t.Fatal(err)
		}
		if err := s.InsertHashes([]constellation.Hash{shared, onlyB}, "song-B"); err != nil {
			t.Fatal(err)
		}
	})

	hist, err := idx.BuildHistogram([]constellation.Hash{shared, onlyA, onlyB})
	if err != nil {
		t.Fatal(err)
	}
	songACounts, songBCounts := 0, 0
	for key, count := range hist {
		switch key.SongID {
		case "song-A":
			songACounts += count
		case "song-B":
			songBCounts += count
		}
	}
	if songACounts != 2 {
		t.Errorf("expected 2 total hits for song-A, got %d", songACounts)
	}
	if songBCounts != 2 {
		t.Errorf("expected 2 total hits for song-B, got %d", songBCounts)
	}
}

func TestMemIndex_buildHistogram_crossProduct(t *testing.T) {
	dbHash := makeHash([8]byte{5, 5, 5, 5, 5, 5, 5, 5}, 50)
	idx := loadMemIndex(t, func(s *SQLiteStore) {
		if err := s.InsertHashes([]constellation.Hash{dbHash}, "song-A"); err != nil {
			t.Fatal(err)
		}
	})

	q1 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 10}
	q2 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 20}
	q3 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 30}
	hist, err := idx.BuildHistogram([]constellation.Hash{q1, q2, q3})
	if err != nil {
		t.Fatal(err)
	}
	expected := map[constellation.SongDelta]int{
		{SongID: "song-A", Delta: 40}: 1,
		{SongID: "song-A", Delta: 30}: 1,
		{SongID: "song-A", Delta: 20}: 1,
	}
	if len(hist) != 3 {
		t.Errorf("expected 3 buckets, got %d: %v", len(hist), hist)
	}
	for key, wantCount := range expected {
		if got := hist[key]; got != wantCount {
			t.Errorf("bucket %v: expected %d, got %d", key, wantCount, got)
		}
	}
}

func TestMemIndex_buildHistogram_emptyResult(t *testing.T) {
	idx := loadMemIndex(t, func(s *SQLiteStore) {})
	queryHash := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0)
	hist, err := idx.BuildHistogram([]constellation.Hash{queryHash})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if hist == nil {
		t.Fatal("expected non-nil map even when empty")
	}
	if len(hist) != 0 {
		t.Errorf("expected empty map, got %d entries", len(hist))
	}
}

func TestMemIndex_bucketAnchorFrames_returnsWinningBucketFrames(t *testing.T) {
	dbHash := makeHash([8]byte{7, 7, 7, 7, 7, 7, 7, 7}, 100)
	idx := loadMemIndex(t, func(s *SQLiteStore) {
		if err := s.InsertHashes([]constellation.Hash{dbHash}, "song-A"); err != nil {
			t.Fatalf("insert: %v", err)
		}
	})

	q1 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 10}
	q2 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 40}
	query := []constellation.Hash{q1, q2}

	frames, err := idx.BucketAnchorFrames(query, constellation.SongDelta{SongID: "song-A", Delta: 90})
	if err != nil {
		t.Fatalf("BucketAnchorFrames: %v", err)
	}
	if len(frames) != 1 || frames[0] != 10 {
		t.Errorf("expected [10] for delta=90 bucket, got %v", frames)
	}

	frames2, err := idx.BucketAnchorFrames(query, constellation.SongDelta{SongID: "song-A", Delta: 60})
	if err != nil {
		t.Fatalf("BucketAnchorFrames: %v", err)
	}
	if len(frames2) != 1 || frames2[0] != 40 {
		t.Errorf("expected [40] for delta=60 bucket, got %v", frames2)
	}
}

func TestMemIndex_bucketAnchorFrames_noMatchEmpty(t *testing.T) {
	idx := loadMemIndex(t, func(s *SQLiteStore) {})
	q := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 5)
	frames, err := idx.BucketAnchorFrames([]constellation.Hash{q}, constellation.SongDelta{SongID: "nope", Delta: 0})
	if err != nil {
		t.Fatalf("BucketAnchorFrames: %v", err)
	}
	if len(frames) != 0 {
		t.Errorf("expected no frames for an unmatched bucket, got %v", frames)
	}
}

func TestMemIndex_insertAndDeleteRefreshIndex(t *testing.T) {
	idx := loadMemIndex(t, func(s *SQLiteStore) {})
	h := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 7)

	// InsertHashes must update the in-memory index AND persist to SQLite so the
	// index stays backed by the same fingerprint_hashes table.
	if err := idx.InsertHashes([]constellation.Hash{h}, "song-A"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	hist, err := idx.BuildHistogram([]constellation.Hash{h})
	if err != nil {
		t.Fatal(err)
	}
	if hist[constellation.SongDelta{SongID: "song-A", Delta: 0}] != 1 {
		t.Errorf("expected indexed hash visible after InsertHashes, got %v", hist)
	}

	if err := idx.DeleteHashes("song-A"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	hist2, err := idx.BuildHistogram([]constellation.Hash{h})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist2) != 0 {
		t.Errorf("expected empty histogram after delete, got %v", hist2)
	}
}

// TestMemIndex_concurrentBuildHistogram_raceFree verifies many goroutines can call
// BuildHistogram concurrently while a writer mutates the index, with no data race
// (run under -race) — the property that makes RADIOSPINS_MATCH_CONCURRENCY > 1 safe.
func TestMemIndex_concurrentBuildHistogram_raceFree(t *testing.T) {
	h := makeHash([8]byte{4, 4, 4, 4, 4, 4, 4, 4}, 5)
	idx := loadMemIndex(t, func(s *SQLiteStore) {
		if err := s.InsertHashes([]constellation.Hash{h}, "song-A"); err != nil {
			t.Fatal(err)
		}
	})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if _, err := idx.BuildHistogram([]constellation.Hash{h}); err != nil {
					t.Errorf("concurrent BuildHistogram: %v", err)
					return
				}
			}
		}()
	}
	// One concurrent writer to exercise the write lock against the readers.
	wg.Add(1)
	go func() {
		defer wg.Done()
		other := makeHash([8]byte{8, 8, 8, 8, 8, 8, 8, 8}, 9)
		for j := 0; j < 20; j++ {
			if err := idx.InsertHashes([]constellation.Hash{other}, "song-B"); err != nil {
				t.Errorf("concurrent InsertHashes: %v", err)
				return
			}
		}
	}()
	wg.Wait()
}

func TestMemIndex_insertHashes_persistsToSQLite(t *testing.T) {
	db := setupTestDB(t)
	idx, err := NewMemIndexStore(db)
	if err != nil {
		t.Fatalf("NewMemIndexStore: %v", err)
	}
	h := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 42)
	if err := idx.InsertHashes([]constellation.Hash{h}, "song-A"); err != nil {
		t.Fatal(err)
	}

	// The SQLite source of truth must carry the row, so CLI/Report readers and a
	// future reload see it.
	var offset int
	if err := db.QueryRow(`SELECT timeOffset FROM fingerprint_hashes WHERE songId = ?`, "song-A").Scan(&offset); err != nil {
		t.Fatalf("query sqlite: %v", err)
	}
	if offset != 42 {
		t.Errorf("expected timeOffset=42 persisted to sqlite, got %d", offset)
	}
}
