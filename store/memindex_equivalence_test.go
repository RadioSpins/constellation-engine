package store

import (
	"encoding/binary"
	"reflect"
	"sort"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
)

// buildFanInCorpus builds a production-shaped corpus: numRows postings spread over
// distinctHashes distinct hash values (so each hash has ~numRows/distinctHashes
// fan-in), all for a single song, plus a query of numQuery hashes drawn from the
// stored set at a fixed alignment delta so there is a genuine winning bucket on top
// of the cross-product noise.
func buildFanInCorpus(numRows, distinctHashes, numQuery, delta int) (dbHashes, queryHashes []constellation.Hash) {
	dbHashes = make([]constellation.Hash, numRows)
	for i := 0; i < numRows; i++ {
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint64(buf, uint64(i%distinctHashes))
		dbHashes[i] = constellation.Hash{Bytes: buf, AnchorFrame: i}
	}
	queryHashes = make([]constellation.Hash, numQuery)
	for i := 0; i < numQuery; i++ {
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint64(buf, uint64(i%distinctHashes))
		// Align to the first occurrence of this hash (AnchorFrame == i%distinctHashes)
		// shifted by delta so deltaT clusters at `delta`.
		queryHashes[i] = constellation.Hash{Bytes: buf, AnchorFrame: (i % distinctHashes) - delta}
	}
	return dbHashes, queryHashes
}

// TestMemIndex_equivalentToSQLite_onFanIn proves the in-memory store yields the
// SAME (songID, Δ) → count histogram AND the same winning-bucket anchor frames as
// the SQLite store on a fan-in-shaped corpus, so the engine's MatchResult
// enrichment statistics are identical whichever store backs it.
func TestMemIndex_equivalentToSQLite_onFanIn(t *testing.T) {
	db := setupTestDB(t)
	sqliteStore := NewSQLiteStore(db)

	const (
		numRows        = 5_000
		distinctHashes = 250
		numQuery       = 300
		delta          = 7
	)
	dbHashes, queryHashes := buildFanInCorpus(numRows, distinctHashes, numQuery, delta)
	if err := sqliteStore.InsertHashes(dbHashes, "song-A"); err != nil {
		t.Fatalf("insert: %v", err)
	}

	memStore, err := NewMemIndexStore(db)
	if err != nil {
		t.Fatalf("NewMemIndexStore: %v", err)
	}

	sqliteHist, err := sqliteStore.BuildHistogram(queryHashes)
	if err != nil {
		t.Fatalf("sqlite BuildHistogram: %v", err)
	}
	memHist, err := memStore.BuildHistogram(queryHashes)
	if err != nil {
		t.Fatalf("mem BuildHistogram: %v", err)
	}
	if !reflect.DeepEqual(sqliteHist, memHist) {
		t.Fatalf("histograms differ: sqlite=%d buckets, mem=%d buckets", len(sqliteHist), len(memHist))
	}

	// Find the winning bucket and compare its anchor frames across both stores.
	var winner constellation.SongDelta
	var best int
	for k, c := range sqliteHist {
		if c > best {
			best = c
			winner = k
		}
	}
	sqliteFrames, err := sqliteStore.BucketAnchorFrames(queryHashes, winner)
	if err != nil {
		t.Fatalf("sqlite BucketAnchorFrames: %v", err)
	}
	memFrames, err := memStore.BucketAnchorFrames(queryHashes, winner)
	if err != nil {
		t.Fatalf("mem BucketAnchorFrames: %v", err)
	}
	sort.Ints(sqliteFrames)
	sort.Ints(memFrames)
	if !reflect.DeepEqual(sqliteFrames, memFrames) {
		t.Errorf("winning-bucket anchor frames differ:\n sqlite=%v\n mem=%v", sqliteFrames, memFrames)
	}
}
