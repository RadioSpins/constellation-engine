package store

import (
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
)

// TestBucketAnchorFrames_returnsWinningBucketFrames verifies that, given the same
// query hashes used to build the histogram, BucketAnchorFrames returns the query
// AnchorFrames that landed in a specific (songID, Δ) bucket — so the engine can
// measure temporal coverage of the winning bucket.
func TestBucketAnchorFrames_returnsWinningBucketFrames(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	// Index one hash key at DB offset 100 for song-A.
	dbHash := makeHash([8]byte{7, 7, 7, 7, 7, 7, 7, 7}, 100)
	if err := s.InsertHashes([]constellation.Hash{dbHash}, "song-A"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Two query hashes with the same bytes at query anchors 10 and 40.
	// deltaT for both = 100 - q → buckets {song-A, 90} and {song-A, 60}.
	q1 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 10}
	q2 := constellation.Hash{Bytes: dbHash.Bytes, AnchorFrame: 40}
	query := []constellation.Hash{q1, q2}

	frames, err := s.BucketAnchorFrames(query, constellation.SongDelta{SongID: "song-A", Delta: 90})
	if err != nil {
		t.Fatalf("BucketAnchorFrames: %v", err)
	}
	if len(frames) != 1 || frames[0] != 10 {
		t.Errorf("expected [10] for delta=90 bucket, got %v", frames)
	}

	frames2, err := s.BucketAnchorFrames(query, constellation.SongDelta{SongID: "song-A", Delta: 60})
	if err != nil {
		t.Fatalf("BucketAnchorFrames: %v", err)
	}
	if len(frames2) != 1 || frames2[0] != 40 {
		t.Errorf("expected [40] for delta=60 bucket, got %v", frames2)
	}
}

func TestBucketAnchorFrames_noMatch_empty(t *testing.T) {
	db := setupTestDB(t)
	s := NewSQLiteStore(db)

	q := makeHash([8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 5)
	frames, err := s.BucketAnchorFrames([]constellation.Hash{q}, constellation.SongDelta{SongID: "nope", Delta: 0})
	if err != nil {
		t.Fatalf("BucketAnchorFrames: %v", err)
	}
	if len(frames) != 0 {
		t.Errorf("expected no frames for an unmatched bucket, got %v", frames)
	}
}
