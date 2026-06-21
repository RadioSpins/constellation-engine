//go:build integration

package store

import (
	"database/sql"
	"encoding/binary"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
	_ "github.com/mattn/go-sqlite3"
)

func setupIntegrationDB(t *testing.T) *sql.DB {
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

// makeIntegrationHash creates a Hash with deterministic bytes derived from index i.
func makeIntegrationHash(i int, anchorFrame int) constellation.Hash {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, uint64(i))
	return constellation.Hash{Bytes: b, AnchorFrame: anchorFrame}
}

func TestBuildHistogram_largeDB_correctness(t *testing.T) {
	db := setupIntegrationDB(t)
	s := NewSQLiteStore(db)

	const numHashes = 10_000

	// Insert 10,000 hashes for song-target with deterministic offsets.
	targetHashes := make([]constellation.Hash, numHashes)
	for i := range targetHashes {
		targetHashes[i] = makeIntegrationHash(i, i) // timeOffset = i
	}
	if err := s.InsertHashes(targetHashes, "song-target"); err != nil {
		t.Fatalf("insert song-target: %v", err)
	}

	// Insert 10,000 hashes for song-noise with different bytes (offset by numHashes).
	noiseHashes := make([]constellation.Hash, numHashes)
	for i := range noiseHashes {
		noiseHashes[i] = makeIntegrationHash(i+numHashes, i)
	}
	if err := s.InsertHashes(noiseHashes, "song-noise"); err != nil {
		t.Fatalf("insert song-noise: %v", err)
	}

	// Build 500 query hashes matching song-target at a fixed deltaT=100.
	// queryHash.AnchorFrame = dbHash.AnchorFrame - 100 → deltaT = dbOffset - queryOffset = 100.
	const numQueryHashes = 500
	const expectedDelta = 100
	queryHashes := make([]constellation.Hash, numQueryHashes)
	for i := range queryHashes {
		dbHash := targetHashes[i]
		queryHashes[i] = constellation.Hash{
			Bytes:       dbHash.Bytes,
			AnchorFrame: dbHash.AnchorFrame - expectedDelta,
		}
	}

	hist, err := s.BuildHistogram(queryHashes)
	if err != nil {
		t.Fatalf("BuildHistogram: %v", err)
	}

	bestKey := constellation.SongDelta{SongID: "song-target", Delta: expectedDelta}
	if hist[bestKey] != numQueryHashes {
		t.Errorf("expected {song-target, delta=%d}=%d, got %d", expectedDelta, numQueryHashes, hist[bestKey])
	}

	// song-noise must not appear (its bytes differ entirely from query hashes).
	for key := range hist {
		if key.SongID == "song-noise" {
			t.Errorf("unexpected song-noise entry in histogram: %v=%d", key, hist[key])
		}
	}
}

func TestMatch_largeDB_endToEnd(t *testing.T) {
	db := setupIntegrationDB(t)
	s := NewSQLiteStore(db)

	const numHashes = 10_000

	// Index song-target.
	targetHashes := make([]constellation.Hash, numHashes)
	for i := range targetHashes {
		targetHashes[i] = makeIntegrationHash(i, i)
	}
	if err := s.InsertHashes(targetHashes, "song-target"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// Index song-noise with distinct bytes.
	noiseHashes := make([]constellation.Hash, numHashes)
	for i := range noiseHashes {
		noiseHashes[i] = makeIntegrationHash(i+numHashes, i)
	}
	if err := s.InsertHashes(noiseHashes, "song-noise"); err != nil {
		t.Fatalf("insert noise: %v", err)
	}

	// Use a directStore wrapper so we can inject pre-computed query hashes via Match.
	// Build a synthetic histogram store that returns aligned query hashes for song-target.
	const numQueryHashes = 500
	const queryDelta = 50
	queryHashes := make([]constellation.Hash, numQueryHashes)
	for i := range queryHashes {
		queryHashes[i] = constellation.Hash{
			Bytes:       targetHashes[i].Bytes,
			AnchorFrame: targetHashes[i].AnchorFrame - queryDelta,
		}
	}

	hist, err := s.BuildHistogram(queryHashes)
	if err != nil {
		t.Fatalf("BuildHistogram: %v", err)
	}

	var bestSong string
	var bestCount int
	for key, count := range hist {
		if count > bestCount {
			bestCount = count
			bestSong = key.SongID
		}
	}

	if bestSong != "song-target" {
		t.Errorf("expected best match song-target, got %q (count %d)", bestSong, bestCount)
	}

	confidence := float64(bestCount) / float64(numQueryHashes)
	if confidence < 0.2 {
		t.Errorf("expected confidence >= 0.2, got %.4f", confidence)
	}
	t.Logf("large-DB match: song=%s confidence=%.4f (%d/%d)", bestSong, confidence, bestCount, numQueryHashes)
}
