package store

import (
	"database/sql"
	"encoding/binary"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
	_ "github.com/mattn/go-sqlite3"
)

// setupBenchSQLite opens a fresh in-memory SQLite DB with the fingerprint schema
// migrated, for benchmarks (the *testing.T helper setupTestDB cannot take a *B).
func setupBenchSQLite(b *testing.B) *sql.DB {
	b.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	if err := Migrate(db); err != nil {
		b.Fatalf("migrate: %v", err)
	}
	b.Cleanup(func() { db.Close() })
	return db
}

// Production-representative benchmark (grounded against the measured live shape):
//   ~500K rows, ~6K distinct hash values (~80x fan-in), ~25K query hashes.
//
// Measured baselines (Apple M2 Pro, 12 cores, 16 GB RAM, 2026-06-04):
//   BenchmarkMatchPath_SQLite_prodShape:  ~1.6 s/op   (matches the PRD's ~1.64 s)
//   BenchmarkMatchPath_MemIndex_prodShape: ~6 ms/op   (~250x faster)
//
// The SQLite path issues ~28 batched `hash IN (...)` scans against idx_fp_hash and
// pays the full fan-in cross-product per match; the in-memory path is O(query-hash)
// map lookups. BenchmarkMemIndex_Load measures the one-time boot cost of building
// the index from the table.
//
// prodShape mirrors the production DB: a single song, heavy per-hash fan-in.
const (
	prodNumRows        = 500_000
	prodDistinctHashes = 6_000
	prodNumQuery       = 25_000
	prodDelta          = 100
)

// buildProdShapeCorpus returns DB hashes (numRows over distinctHashes distinct
// values) and a query of numQuery hashes aligned at a fixed delta, reproducing the
// ~80x fan-in cross-product the production matcher actually faces.
func buildProdShapeCorpus() (dbHashes, queryHashes []constellation.Hash) {
	dbHashes = make([]constellation.Hash, prodNumRows)
	for i := 0; i < prodNumRows; i++ {
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint64(buf, uint64(i%prodDistinctHashes))
		dbHashes[i] = constellation.Hash{Bytes: buf, AnchorFrame: i}
	}
	queryHashes = make([]constellation.Hash, prodNumQuery)
	for i := 0; i < prodNumQuery; i++ {
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint64(buf, uint64(i%prodDistinctHashes))
		queryHashes[i] = constellation.Hash{Bytes: buf, AnchorFrame: (i % prodDistinctHashes) - prodDelta}
	}
	return dbHashes, queryHashes
}

func setupProdShapeDB(b *testing.B) (*SQLiteStore, []constellation.Hash) {
	b.Helper()
	db := setupBenchSQLite(b)
	s := NewSQLiteStore(db)
	dbHashes, queryHashes := buildProdShapeCorpus()
	if err := s.InsertHashes(dbHashes, "song-prod"); err != nil {
		b.Fatalf("insert: %v", err)
	}
	return s, queryHashes
}

func BenchmarkMatchPath_SQLite_prodShape(b *testing.B) {
	s, queryHashes := setupProdShapeDB(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.BuildHistogram(queryHashes); err != nil {
			b.Fatalf("BuildHistogram: %v", err)
		}
	}
}

func BenchmarkMatchPath_MemIndex_prodShape(b *testing.B) {
	s, queryHashes := setupProdShapeDB(b)
	mem, err := NewMemIndexStore(s.db)
	if err != nil {
		b.Fatalf("NewMemIndexStore: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mem.BuildHistogram(queryHashes); err != nil {
			b.Fatalf("BuildHistogram: %v", err)
		}
	}
}

func BenchmarkMemIndex_Load_prodShape(b *testing.B) {
	s, _ := setupProdShapeDB(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := NewMemIndexStore(s.db); err != nil {
			b.Fatalf("NewMemIndexStore: %v", err)
		}
	}
}
