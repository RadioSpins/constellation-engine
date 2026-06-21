package constellation

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// sqliteStore is a minimal in-test store backed by SQLite for integration testing.
// It uses a different schema column name (song_id / time_offset) to exercise the
// engine independently of the production store package.
type sqliteStore struct {
	db *sql.DB
}

func newSQLiteStore(t *testing.T) *sqliteStore {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	if _, err := db.Exec(`CREATE TABLE fingerprint_hashes (
		hash BLOB NOT NULL,
		song_id TEXT NOT NULL,
		time_offset INTEGER NOT NULL
	); CREATE INDEX idx_hash ON fingerprint_hashes(hash);`); err != nil {
		t.Fatalf("create table: %v", err)
	}

	return &sqliteStore{db: db}
}

func (s *sqliteStore) InsertHashes(hashes []Hash, songID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO fingerprint_hashes (hash, song_id, time_offset) VALUES (?,?,?)`)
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

func (s *sqliteStore) BuildHistogram(hashes []Hash) (map[SongDelta]int, error) {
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
			"SELECT song_id, time_offset, hash FROM fingerprint_hashes WHERE hash IN ("+strings.Join(phs, ",")+") ",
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

func (s *sqliteStore) DeleteHashes(songID string) error {
	_, err := s.db.Exec(`DELETE FROM fingerprint_hashes WHERE song_id = ?`, songID)
	return err
}

// BucketAnchorFrames implements CoverageStore for the in-test SQLite store, so the
// coverage path can be exercised end-to-end through Match without depending on the
// production store package.
func (s *sqliteStore) BucketAnchorFrames(hashes []Hash, bucket SongDelta) ([]int, error) {
	var frames []int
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
			"SELECT song_id, time_offset, hash FROM fingerprint_hashes WHERE hash IN ("+strings.Join(phs, ",")+") ",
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
			if sid != bucket.SongID {
				continue
			}
			for _, qOffset := range queryOffsets[string(hashBytes)] {
				if dbOffset-qOffset == bucket.Delta {
					frames = append(frames, qOffset)
				}
			}
		}
		rows.Close()
	}
	return frames, nil
}

// TestMatch_coverageFrames_populatedViaCoverageStore proves Match fills
// CoverageFrames when the backing store implements CoverageStore AND the coverage
// gate is active: a self-match aligns at delta=0 and the winning bucket should span
// most of the clip's frames. Coverage is computed only when the gate is on (a low
// floor of 1 here), matching the engine's lazy-coverage behavior.
func TestMatch_coverageFrames_populatedViaCoverageStore(t *testing.T) {
	t.Setenv(envMinCoverageFrames, "1")

	wav := generateSineWAV(440, 3.0, 44100)

	store := newSQLiteStore(t)
	if _, err := IndexSong(store, "song-cov", wav); err != nil {
		t.Fatalf("IndexSong: %v", err)
	}

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if result == nil {
		t.Fatal("expected a self-match, got nil")
	}
	if result.CoverageFrames <= 0 {
		t.Errorf("expected positive CoverageFrames for a full-clip self-match, got %d", result.CoverageFrames)
	}
}

func TestMatch_transcodingRobustness(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not in PATH, skipping transcoding test")
	}

	wav := generateSineWAV(440, 3.0, 44100)

	tmpDir := t.TempDir()
	wavPath := filepath.Join(tmpDir, "ref.wav")
	if err := os.WriteFile(wavPath, wav, 0644); err != nil {
		t.Fatalf("write wav: %v", err)
	}

	mp3Path := filepath.Join(tmpDir, "transcoded.mp3")
	if out, err := exec.Command("ffmpeg", "-y", "-i", wavPath, "-b:a", "128k", mp3Path).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg mp3 encode: %v\n%s", err, out)
	}

	decodedPath := filepath.Join(tmpDir, "decoded.wav")
	if out, err := exec.Command("ffmpeg", "-y", "-i", mp3Path, "-f", "wav", "-ar", "44100", "-ac", "1", decodedPath).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg mp3 decode: %v\n%s", err, out)
	}

	decodedWav, err := os.ReadFile(decodedPath)
	if err != nil {
		t.Fatalf("read decoded wav: %v", err)
	}

	store := newSQLiteStore(t)
	n, err := IndexSong(store, "test-song", wav)
	if err != nil {
		t.Fatalf("IndexSong: %v", err)
	}
	if n == 0 {
		t.Fatal("IndexSong produced 0 hashes")
	}
	t.Logf("indexed %d hashes", n)

	result, err := Match(store, decodedWav)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if result == nil {
		t.Fatal("Match returned nil — transcoded audio was not recognized")
	}
	if result.SongID != "test-song" {
		t.Errorf("matched wrong song: %s", result.SongID)
	}
	if result.Confidence < 0.05 {
		t.Errorf("confidence too low: %.4f (expected > 0.05)", result.Confidence)
	}
	t.Logf("transcoded match: song=%s confidence=%.4f", result.SongID, result.Confidence)
}
