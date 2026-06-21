package store

import (
	"database/sql"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
	_ "github.com/mattn/go-sqlite3"
)

func setupTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func makeHash(b [8]byte, anchorFrame int) constellation.Hash {
	return constellation.Hash{Bytes: b[:], AnchorFrame: anchorFrame}
}

func TestMigrate_idempotent(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := Migrate(db); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestInsertAndQueryHits(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	h1 := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 10)
	h2 := makeHash([8]byte{9, 10, 11, 12, 13, 14, 15, 16}, 20)
	h3 := makeHash([8]byte{17, 18, 19, 20, 21, 22, 23, 24}, 30)

	if err := s.InsertHashes([]constellation.Hash{h1, h2, h3}, "song-A"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	hist, err := s.BuildHistogram([]constellation.Hash{h1, h2, h3})
	if err != nil {
		t.Fatalf("BuildHistogram: %v", err)
	}

	// All 3 hashes match their own DB entry at delta=0 (queryOffset == dbOffset for each).
	// They all land in the same bucket {song-A, delta=0} with count=3.
	if len(hist) != 1 {
		t.Errorf("expected 1 bucket (all at deltaT=0), got %d: %v", len(hist), hist)
	}
	expected := constellation.SongDelta{SongID: "song-A", Delta: 0}
	if hist[expected] != 3 {
		t.Errorf("expected bucket {song-A, 0}=3, got %d", hist[expected])
	}
}

func TestBuildHistogram_returnsAlignmentData(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	// Index h1 at anchor frame 50 (DB offset = 50).
	h1 := makeHash([8]byte{1, 1, 1, 1, 1, 1, 1, 1}, 50)
	if err := s.InsertHashes([]constellation.Hash{h1}, "song-A"); err != nil {
		t.Fatal(err)
	}

	// Query with same hash bytes but different anchor frame (simulating query offset 10).
	queryHash := constellation.Hash{Bytes: h1.Bytes, AnchorFrame: 10}
	hist, err := s.BuildHistogram([]constellation.Hash{queryHash})
	if err != nil {
		t.Fatal(err)
	}

	// deltaT = DBOffset(50) - QueryOffset(10) = 40
	expected := constellation.SongDelta{SongID: "song-A", Delta: 40}
	if count := hist[expected]; count != 1 {
		t.Errorf("expected bucket {song-A, 40}=1, got %d (full histogram: %v)", count, hist)
	}
}

func TestBuildHistogram_multipleSongs(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	shared := makeHash([8]byte{1, 1, 1, 1, 1, 1, 1, 1}, 0)
	onlyA := makeHash([8]byte{2, 2, 2, 2, 2, 2, 2, 2}, 1)
	onlyB := makeHash([8]byte{3, 3, 3, 3, 3, 3, 3, 3}, 2)

	if err := s.InsertHashes([]constellation.Hash{shared, onlyA}, "song-A"); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertHashes([]constellation.Hash{shared, onlyB}, "song-B"); err != nil {
		t.Fatal(err)
	}

	hist, err := s.BuildHistogram([]constellation.Hash{shared, onlyA, onlyB})
	if err != nil {
		t.Fatal(err)
	}

	songACounts := 0
	songBCounts := 0
	for key, count := range hist {
		if key.SongID == "song-A" {
			songACounts += count
		} else if key.SongID == "song-B" {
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

func TestBuildHistogram_crossProduct(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	// Index 1 hash at DB offset 50 for song-A.
	dbHash := makeHash([8]byte{5, 5, 5, 5, 5, 5, 5, 5}, 50)
	if err := s.InsertHashes([]constellation.Hash{dbHash}, "song-A"); err != nil {
		t.Fatal(err)
	}

	// Query with 3 hashes sharing the same bytes but different anchor frames (10, 20, 30).
	q1 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 10}
	q2 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 20}
	q3 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 30}

	hist, err := s.BuildHistogram([]constellation.Hash{q1, q2, q3})
	if err != nil {
		t.Fatal(err)
	}

	// Expected: deltaT = 50-10=40, 50-20=30, 50-30=20.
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

func TestBuildHistogram_emptyResult(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	queryHash := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0)
	hist, err := s.BuildHistogram([]constellation.Hash{queryHash})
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

func TestDeleteHashes(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	h1 := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0)
	if err := s.InsertHashes([]constellation.Hash{h1}, "song-A"); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteHashes("song-A"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	hist, err := s.BuildHistogram([]constellation.Hash{h1})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 0 {
		t.Errorf("expected empty histogram after delete, got %d entries", len(hist))
	}
}

func TestDeleteHashes_noOp(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	if err := s.DeleteHashes("nonexistent"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInsertHashes_anchorFrameStored(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	h := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 42)
	if err := s.InsertHashes([]constellation.Hash{h}, "song-A"); err != nil {
		t.Fatal(err)
	}

	var offset int
	if err := db.QueryRow(`SELECT timeOffset FROM fingerprint_hashes WHERE songId = ?`, "song-A").Scan(&offset); err != nil {
		t.Fatalf("query: %v", err)
	}
	if offset != 42 {
		t.Errorf("expected timeOffset=42, got %d", offset)
	}
}
