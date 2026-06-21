package store

import (
	"testing"
	"time"
)

// memIndexMatchLatencyCeiling is the regression guard: a single production-shaped
// in-memory match must stay far below the measured ~1.6 s SQLite path. The bench
// measures ~35 ms/op; 250 ms leaves generous headroom for slower CI nodes while
// still catching a regression that reintroduces SQLite-class latency (an order of
// magnitude away). If this fails, the in-memory path has regressed — investigate
// before raising the ceiling.
const memIndexMatchLatencyCeiling = 250 * time.Millisecond

// TestMemIndex_matchLatencyRegressionGuard fails if a single production-shaped
// in-memory match exceeds the ceiling, guarding the speedup the PRD requires.
func TestMemIndex_matchLatencyRegressionGuard(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping production-shape latency guard in -short mode")
	}
	if raceEnabled {
		t.Skip("skipping latency guard under -race (instrumentation invalidates wall-clock timing)")
	}

	db := setupTestDB(t)
	s := NewSQLiteStore(db)
	dbHashes, queryHashes := buildProdShapeCorpus()
	if err := s.InsertHashes(dbHashes, "song-prod"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	mem, err := NewMemIndexStore(db)
	if err != nil {
		t.Fatalf("NewMemIndexStore: %v", err)
	}

	// Warm one match (ignore the first to avoid measuring lazy allocator warmup),
	// then time a clean run.
	if _, err := mem.BuildHistogram(queryHashes); err != nil {
		t.Fatalf("warmup BuildHistogram: %v", err)
	}
	start := time.Now()
	if _, err := mem.BuildHistogram(queryHashes); err != nil {
		t.Fatalf("BuildHistogram: %v", err)
	}
	elapsed := time.Since(start)

	if elapsed > memIndexMatchLatencyCeiling {
		t.Errorf("in-memory match latency regressed: %v > ceiling %v (production shape: %d rows, %d distinct, %d query)",
			elapsed, memIndexMatchLatencyCeiling, prodNumRows, prodDistinctHashes, prodNumQuery)
	}
}
