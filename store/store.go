package store

import "github.com/fernandoania/constellation-engine/constellation"

// Store defines the interface for fingerprint hash persistence.
type Store interface {
	InsertHashes(hashes []constellation.Hash, songID string) error
	// BuildHistogram queries the DB for hashes matching the given query hashes
	// and returns a map from (songID, deltaT) to hit count directly, without
	// materialising an intermediate []HashHit slice.
	BuildHistogram(hashes []constellation.Hash) (map[constellation.SongDelta]int, error)
	DeleteHashes(songID string) error
}
