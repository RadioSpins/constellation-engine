package store

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/fernandoania/constellation-engine/constellation"
	_ "github.com/mattn/go-sqlite3"
)

// SQLiteStore implements Store backed by a SQLite database.
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore creates a new SQLiteStore from an existing *sql.DB.
func NewSQLiteStore(db *sql.DB) *SQLiteStore {
	return &SQLiteStore{db: db}
}

// Migrate creates the fingerprint_hashes table and index idempotently.
func Migrate(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS fingerprint_hashes (
			hash       BLOB    NOT NULL,
			songId     TEXT    NOT NULL,
			timeOffset INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_fp_hash ON fingerprint_hashes(hash);
	`)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// InsertHashes stores hashes for a song, using each Hash's AnchorFrame as the time offset.
func (s *SQLiteStore) InsertHashes(hashes []constellation.Hash, songID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`INSERT INTO fingerprint_hashes (hash, songId, timeOffset) VALUES (?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer stmt.Close()

	for _, h := range hashes {
		if _, err := stmt.Exec(h.Bytes, songID, h.AnchorFrame); err != nil {
			return fmt.Errorf("insert hash: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

const batchSize = 900 // stay under SQLite's SQLITE_MAX_VARIABLE_NUMBER (999)

// BuildHistogram queries the DB for hashes matching the given query hashes and
// streams results directly into a (SongDelta → count) histogram map, without
// ever materialising an intermediate []HashHit slice. deltaT = DBOffset - QueryOffset.
// Returns an empty (non-nil) map when no query hashes match the DB.
func (s *SQLiteStore) BuildHistogram(hashes []constellation.Hash) (map[constellation.SongDelta]int, error) {
	hist := make(map[constellation.SongDelta]int)

	for start := 0; start < len(hashes); start += batchSize {
		end := start + batchSize
		if end > len(hashes) {
			end = len(hashes)
		}
		batch := hashes[start:end]

		// Collect unique hash bytes and all query AnchorFrames per unique byte key.
		queryOffsets := make(map[string][]int) // hash bytes → list of query AnchorFrames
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

		query := "SELECT songId, timeOffset, hash FROM fingerprint_hashes WHERE hash IN (" + strings.Join(phs, ",") + ")"
		rows, err := s.db.Query(query, uniqueArgs...)
		if err != nil {
			return nil, fmt.Errorf("batch query: %w", err)
		}
		for rows.Next() {
			var songID string
			var dbOffset int
			var hashBytes []byte
			if err := rows.Scan(&songID, &dbOffset, &hashBytes); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan: %w", err)
			}
			// For each query anchor that shares these bytes, increment the histogram bucket.
			for _, qOffset := range queryOffsets[string(hashBytes)] {
				key := constellation.SongDelta{SongID: songID, Delta: dbOffset - qOffset}
				hist[key]++
			}
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("rows close: %w", err)
		}
	}

	return hist, nil
}

// BucketAnchorFrames returns the query AnchorFrames whose hits fall in the given
// (songID, Δ) bucket, letting the engine measure the temporal span of the winning
// match. It re-runs the same hash-IN query as BuildHistogram but keeps only the
// query anchors that produced a hit at the target song and delta. Implements the
// optional constellation.CoverageStore capability.
func (s *SQLiteStore) BucketAnchorFrames(hashes []constellation.Hash, bucket constellation.SongDelta) ([]int, error) {
	var frames []int

	for start := 0; start < len(hashes); start += batchSize {
		end := start + batchSize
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

		query := "SELECT songId, timeOffset, hash FROM fingerprint_hashes WHERE hash IN (" + strings.Join(phs, ",") + ")"
		rows, err := s.db.Query(query, uniqueArgs...)
		if err != nil {
			return nil, fmt.Errorf("bucket anchor query: %w", err)
		}
		for rows.Next() {
			var songID string
			var dbOffset int
			var hashBytes []byte
			if err := rows.Scan(&songID, &dbOffset, &hashBytes); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan: %w", err)
			}
			if songID != bucket.SongID {
				continue
			}
			for _, qOffset := range queryOffsets[string(hashBytes)] {
				if dbOffset-qOffset == bucket.Delta {
					frames = append(frames, qOffset)
				}
			}
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("rows close: %w", err)
		}
	}

	return frames, nil
}

// DeleteHashes removes all hashes for a given song ID.
func (s *SQLiteStore) DeleteHashes(songID string) error {
	_, err := s.db.Exec(`DELETE FROM fingerprint_hashes WHERE songId = ?`, songID)
	if err != nil {
		return fmt.Errorf("delete hashes: %w", err)
	}
	return nil
}
