package store

import (
	"database/sql"
	"fmt"
	"sync"

	"github.com/fernandoania/constellation-engine/constellation"
)

// postEntry is one posting in the inverted index: a song (by interned index) and
// the DB time offset (anchor frame) at which the hash occurs. Packing the song as
// a uint32 index — rather than repeating the songID string per row — keeps the
// per-posting footprint small (8 bytes) so the whole index fits comfortably under
// GOMEMLIMIT for the current single-song catalog and scales with row count, not
// string length.
type postEntry struct {
	songIdx uint32
	offset  int32
}

// MemIndexStore is an in-memory posting-list implementation of constellation.Store
// (and constellation.CoverageStore). It loads fingerprint_hashes once at startup
// into map[hashBytes][]postEntry, turning BuildHistogram from ~28 batched SQLite
// scans into O(query-hash) map lookups. SQLite remains the durable source of truth:
// InsertHashes/DeleteHashes write through to the table and update the in-memory
// index, so CLI/Report readers and a future reload stay consistent.
//
// The index is guarded by an RWMutex: BuildHistogram/BucketAnchorFrames take the
// read lock (so many fingerprint workers can match concurrently), while
// InsertHashes/DeleteHashes take the write lock.
type MemIndexStore struct {
	db *sql.DB

	mu       sync.RWMutex
	postings map[string][]postEntry // hash bytes → postings
	songs    []string               // songIdx → songID
	songIdx  map[string]uint32      // songID → songIdx (intern table)
}

// NewMemIndexStore builds the in-memory index from the durable fingerprint_hashes
// table. The table must already exist (run Migrate first). The DB handle is
// retained so writes (IndexSong) stay persisted to the source of truth.
func NewMemIndexStore(db *sql.DB) (*MemIndexStore, error) {
	s := &MemIndexStore{
		db:       db,
		postings: make(map[string][]postEntry),
		songIdx:  make(map[string]uint32),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// load reads every fingerprint_hashes row into the in-memory posting lists. It is
// called once at construction; the caller holds no lock (the store is not yet
// shared).
func (s *MemIndexStore) load() error {
	rows, err := s.db.Query(`SELECT hash, songId, timeOffset FROM fingerprint_hashes`)
	if err != nil {
		return fmt.Errorf("memindex load query: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var hashBytes []byte
		var songID string
		var offset int
		if err := rows.Scan(&hashBytes, &songID, &offset); err != nil {
			return fmt.Errorf("memindex load scan: %w", err)
		}
		s.addPosting(hashBytes, songID, offset)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("memindex load rows: %w", err)
	}
	return nil
}

// internSong returns the interned index for songID, allocating one on first sight.
// The caller must hold the write lock.
func (s *MemIndexStore) internSong(songID string) uint32 {
	if idx, ok := s.songIdx[songID]; ok {
		return idx
	}
	idx := uint32(len(s.songs))
	s.songs = append(s.songs, songID)
	s.songIdx[songID] = idx
	return idx
}

// addPosting appends one posting for the given hash bytes. The caller must hold
// the write lock (or be in single-threaded construction).
func (s *MemIndexStore) addPosting(hashBytes []byte, songID string, offset int) {
	idx := s.internSong(songID)
	key := string(hashBytes)
	s.postings[key] = append(s.postings[key], postEntry{songIdx: idx, offset: int32(offset)})
}

// BuildHistogram returns a (songID, deltaT) → count histogram by looking up each
// query hash in the in-memory postings. deltaT = DBOffset - QueryOffset, exactly
// matching SQLiteStore.BuildHistogram so the engine's enrichment statistics are
// identical regardless of the backing store. Returns an empty (non-nil) map when
// nothing matches.
func (s *MemIndexStore) BuildHistogram(hashes []constellation.Hash) (map[constellation.SongDelta]int, error) {
	hist := make(map[constellation.SongDelta]int)

	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range hashes {
		entries, ok := s.postings[string(h.Bytes)]
		if !ok {
			continue
		}
		for _, e := range entries {
			key := constellation.SongDelta{
				SongID: s.songs[e.songIdx],
				Delta:  int(e.offset) - h.AnchorFrame,
			}
			hist[key]++
		}
	}
	return hist, nil
}

// BucketAnchorFrames returns the query AnchorFrames whose hits fall in the given
// (songID, Δ) bucket — the in-memory counterpart of SQLiteStore.BucketAnchorFrames,
// letting the engine measure the temporal span of the winning match. Implements
// constellation.CoverageStore.
func (s *MemIndexStore) BucketAnchorFrames(hashes []constellation.Hash, bucket constellation.SongDelta) ([]int, error) {
	var frames []int

	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range hashes {
		entries, ok := s.postings[string(h.Bytes)]
		if !ok {
			continue
		}
		for _, e := range entries {
			if s.songs[e.songIdx] != bucket.SongID {
				continue
			}
			if int(e.offset)-h.AnchorFrame == bucket.Delta {
				frames = append(frames, h.AnchorFrame)
			}
		}
	}
	return frames, nil
}

// InsertHashes persists the hashes to the durable fingerprint_hashes table and
// adds them to the in-memory index, keeping the two in sync. SQLite remains the
// source of truth.
func (s *MemIndexStore) InsertHashes(hashes []constellation.Hash, songID string) error {
	sqliteStore := &SQLiteStore{db: s.db}
	if err := sqliteStore.InsertHashes(hashes, songID); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hashes {
		s.addPosting(h.Bytes, songID, h.AnchorFrame)
	}
	return nil
}

// DeleteHashes removes a song's hashes from the durable table and the in-memory
// index. The song's interned index is retained (left dangling) rather than
// compacted, which is safe because BuildHistogram only ever dereferences indices
// that still have postings.
func (s *MemIndexStore) DeleteHashes(songID string) error {
	sqliteStore := &SQLiteStore{db: s.db}
	if err := sqliteStore.DeleteHashes(songID); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	idx, ok := s.songIdx[songID]
	if !ok {
		return nil
	}
	for key, entries := range s.postings {
		kept := entries[:0]
		for _, e := range entries {
			if e.songIdx != idx {
				kept = append(kept, e)
			}
		}
		if len(kept) == 0 {
			delete(s.postings, key)
		} else {
			s.postings[key] = kept
		}
	}
	return nil
}
