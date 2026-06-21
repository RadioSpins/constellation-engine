package constellation

import (
	"database/sql"
	"encoding/binary"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// inMemSQLiteStore is a minimal SQLite-backed Store used only by engine benchmarks.
// It duplicates BuildHistogram logic here to avoid a circular import between
// the constellation and store packages.
type inMemSQLiteStore struct {
	db *sql.DB
}

func newInMemSQLiteStore(b *testing.B) *inMemSQLiteStore {
	b.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE fingerprint_hashes (hash BLOB NOT NULL, songId TEXT NOT NULL, timeOffset INTEGER NOT NULL);
		CREATE INDEX idx_fp_hash ON fingerprint_hashes(hash);
	`); err != nil {
		b.Fatalf("migrate: %v", err)
	}
	b.Cleanup(func() { db.Close() })
	return &inMemSQLiteStore{db: db}
}

func (s *inMemSQLiteStore) InsertHashes(hashes []Hash, songID string) error {
	tx, _ := s.db.Begin()
	stmt, err := tx.Prepare(`INSERT INTO fingerprint_hashes (hash, songId, timeOffset) VALUES (?,?,?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, h := range hashes {
		if _, err := stmt.Exec(h.Bytes, songID, h.AnchorFrame); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *inMemSQLiteStore) BuildHistogram(hashes []Hash) (map[SongDelta]int, error) {
	hist := make(map[SongDelta]int)
	const batchSz = 900
	for start := 0; start < len(hashes); start += batchSz {
		end := start + batchSz
		if end > len(hashes) {
			end = len(hashes)
		}
		batch := hashes[start:end]

		queryOffsets := make(map[string][]int)
		var uniqueArgs []interface{}
		var phs []string
		for _, h := range batch {
			key := string(h.Bytes)
			if _, seen := queryOffsets[key]; !seen {
				uniqueArgs = append(uniqueArgs, h.Bytes)
				phs = append(phs, "?")
			}
			queryOffsets[key] = append(queryOffsets[key], h.AnchorFrame)
		}

		rows, err := s.db.Query(
			"SELECT songId, timeOffset, hash FROM fingerprint_hashes WHERE hash IN ("+strings.Join(phs, ",")+")",
			uniqueArgs...,
		)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var sid string
			var dbOffset int
			var hashBytes []byte
			if err := rows.Scan(&sid, &dbOffset, &hashBytes); err != nil {
				rows.Close()
				return nil, err
			}
			for _, qOffset := range queryOffsets[string(hashBytes)] {
				hist[SongDelta{SongID: sid, Delta: dbOffset - qOffset}]++
			}
		}
		rows.Close()
	}
	return hist, nil
}

func (s *inMemSQLiteStore) DeleteHashes(songID string) error {
	_, err := s.db.Exec(`DELETE FROM fingerprint_hashes WHERE songId = ?`, songID)
	return err
}

func BenchmarkMatch_500kHashDB(b *testing.B) {
	s := newInMemSQLiteStore(b)

	const numHashes = 500_000
	hashes := make([]Hash, numHashes)
	for i := range hashes {
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint64(buf, uint64(i))
		hashes[i] = Hash{Bytes: buf, AnchorFrame: i}
	}
	if err := s.InsertHashes(hashes, "song-bench"); err != nil {
		b.Fatalf("insert: %v", err)
	}

	queryHashes := make([]Hash, 500)
	for i := range queryHashes {
		queryHashes[i] = Hash{
			Bytes:       hashes[i].Bytes,
			AnchorFrame: hashes[i].AnchorFrame - 100,
		}
	}

	// alignedStore wraps inMemSQLiteStore and injects the pre-built query hashes
	// so Match exercises the full BuildHistogram → best-song path.
	type alignedStore struct{ *inMemSQLiteStore }

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hist, err := s.BuildHistogram(queryHashes)
		if err != nil {
			b.Fatalf("BuildHistogram: %v", err)
		}
		var bestCount int
		for _, count := range hist {
			if count > bestCount {
				bestCount = count
			}
		}
	}
}
