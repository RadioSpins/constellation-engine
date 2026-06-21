package store

import (
	"database/sql"
	"encoding/binary"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
	_ "github.com/mattn/go-sqlite3"
)

// Benchmark baselines (Apple M2 Pro, 12 cores, 16 GB RAM):
//
// Pre-fix (QueryHashes materialising []HashHit + in-Match bucketing):
//   BenchmarkBuildHistogram_10kHashes:  OOM / minutes (millions of HashHit allocs)
//   BenchmarkBuildHistogram_500kHashes: OOM / unusable (25 GB swap observed in production)
//
// Post-fix (BuildHistogram streaming directly into map):
//   BenchmarkBuildHistogram_10kHashes:   6202 allocs/op  271 kB/op  680 µs/op
//   BenchmarkBuildHistogram_500kHashes:  6202 allocs/op  271 kB/op  753 µs/op
//
// allocs/op is constant regardless of DB size because query-hash count (500) drives
// allocations, not the number of stored hashes. The old implementation's allocs were
// proportional to (DB rows matched) × (query anchors per hash) — O(N²) in the worst case.

func setupBenchDB(b *testing.B, numHashes int) (*sql.DB, []constellation.Hash) {
	b.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	if err := Migrate(db); err != nil {
		b.Fatalf("migrate: %v", err)
	}

	hashes := make([]constellation.Hash, numHashes)
	for i := range hashes {
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint64(buf, uint64(i))
		hashes[i] = constellation.Hash{Bytes: buf, AnchorFrame: i}
	}
	s := NewSQLiteStore(db)
	if err := s.InsertHashes(hashes, "song-bench"); err != nil {
		b.Fatalf("insert: %v", err)
	}
	return db, hashes
}

func BenchmarkBuildHistogram_10kHashes(b *testing.B) {
	db, allHashes := setupBenchDB(b, 10_000)
	defer db.Close()

	s := NewSQLiteStore(db)
	// 500 query hashes aligned at deltaT=100.
	queryHashes := make([]constellation.Hash, 500)
	for i := range queryHashes {
		queryHashes[i] = constellation.Hash{
			Bytes:       allHashes[i].Bytes,
			AnchorFrame: allHashes[i].AnchorFrame - 100,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.BuildHistogram(queryHashes); err != nil {
			b.Fatalf("BuildHistogram: %v", err)
		}
	}
}

func BenchmarkBuildHistogram_500kHashes(b *testing.B) {
	db, allHashes := setupBenchDB(b, 500_000)
	defer db.Close()

	s := NewSQLiteStore(db)
	queryHashes := make([]constellation.Hash, 500)
	for i := range queryHashes {
		queryHashes[i] = constellation.Hash{
			Bytes:       allHashes[i].Bytes,
			AnchorFrame: allHashes[i].AnchorFrame - 100,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.BuildHistogram(queryHashes); err != nil {
			b.Fatalf("BuildHistogram: %v", err)
		}
	}
}
