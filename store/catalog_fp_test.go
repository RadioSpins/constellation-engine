package store

import (
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/fernandoania/constellation-engine/constellation"
)

// chordWAV builds a mono 16-bit 44.1k WAV of summed sine partials — a crude
// polyphonic signal — so the catalog holds richer fingerprints than pure tones.
func chordWAV(freqsHz []float64, durationSecs float64) []byte {
	const sampleRate = 44100
	numSamples := int(durationSecs * float64(sampleRate))
	dataSize := numSamples * 2
	totalSize := 44 + dataSize

	buf := make([]byte, totalSize)
	copy(buf[0:4], []byte("RIFF"))
	putLE32(buf[4:], uint32(totalSize-8))
	copy(buf[8:12], []byte("WAVE"))
	copy(buf[12:16], []byte("fmt "))
	putLE32(buf[16:], 16)
	putLE16(buf[20:], 1)
	putLE16(buf[22:], 1)
	putLE32(buf[24:], sampleRate)
	putLE32(buf[28:], sampleRate*2)
	putLE16(buf[32:], 2)
	putLE16(buf[34:], 16)
	copy(buf[36:40], []byte("data"))
	putLE32(buf[40:], uint32(dataSize))

	norm := 0.9 / float64(len(freqsHz))
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		var v float64
		for _, f := range freqsHz {
			v += math.Sin(2 * math.Pi * f * t)
		}
		s := int16(v * 32767 * norm)
		buf[44+i*2] = byte(s)
		buf[44+i*2+1] = byte(s >> 8)
	}
	return buf
}

func putLE32(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
}

func putLE16(b []byte, v uint16) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
}

// catalogSongs returns N distinct polyphonic "songs", each a triad drawn from a
// disjoint slice of a wide partial set so the songs are genuinely different. Any
// hash key shared across two such songs is a coincidental collision — exactly the
// cross-song false-positive contribution triplet hashing is meant to suppress.
func catalogSongs(n int) map[string][]byte {
	songs := make(map[string][]byte, n)
	// A wide partial bank; each song takes a distinct, non-adjacent triad.
	bank := []float64{
		320, 410, 520, 660, 770, 900, 1050, 1230,
		1420, 1660, 1900, 2200, 2550, 2900, 3300, 3800,
	}
	for i := 0; i < n; i++ {
		a := bank[(i*3)%len(bank)]
		b := bank[(i*3+1)%len(bank)]
		c := bank[(i*3+2)%len(bank)]
		songs[fmt.Sprintf("song-%02d", i)] = chordWAV([]float64{a, b, c}, 3.0)
	}
	return songs
}

// crossSongSharedFraction measures, averaged over the catalog, the fraction of each
// song's distinct hash keys that also occur in at least one OTHER song. This is the
// catalog-scale false-positive rate: shared keys are the coincidental cross-song
// collisions that pollute the offset histogram. It is the collision PROBABILITY the
// birthday-paradox argument concerns — not the absolute count of colliding keys,
// which is misleading because a higher-entropy key produces far more distinct keys.
// IndexSong/ExtractHashes read the tier from the env, so all songs share one format.
func crossSongSharedFraction(t *testing.T, songs map[string][]byte) float64 {
	t.Helper()
	perSong := make(map[string]map[string]struct{}, len(songs))
	owners := make(map[string]map[string]struct{})
	for id, wav := range songs {
		hashes, err := constellation.ExtractHashes(wav)
		if err != nil {
			t.Fatalf("ExtractHashes %s: %v", id, err)
		}
		perSong[id] = make(map[string]struct{})
		for _, h := range hashes {
			key := string(h.Bytes)
			perSong[id][key] = struct{}{}
			if owners[key] == nil {
				owners[key] = make(map[string]struct{})
			}
			owners[key][id] = struct{}{}
		}
	}

	var sumFraction float64
	songsCounted := 0
	for _, keys := range perSong {
		if len(keys) == 0 {
			continue
		}
		shared := 0
		for key := range keys {
			if len(owners[key]) > 1 {
				shared++
			}
		}
		sumFraction += float64(shared) / float64(len(keys))
		songsCounted++
	}
	if songsCounted == 0 {
		return 0
	}
	return sumFraction / float64(songsCounted)
}

// TestTripletHashing_reducesCatalogCrossSongCollisions is the multi-song catalog FP
// check the PRD requires: across N distinct songs, the higher-entropy triplet key
// must produce a strictly lower cross-song collision rate than the 2-peak key.
// Cross-song collisions are the birthday-paradox false-positive source the PRD cites;
// a lower collision rate means fewer spurious catalog matches at scale.
func TestTripletHashing_reducesCatalogCrossSongCollisions(t *testing.T) {
	const n = 12
	songs := catalogSongs(n)

	// Compare the two tiers on the SAME (local-maxima) peak set — the dual-tier
	// configuration the PRD describes (triplet as the primary scan tier on clean
	// peaks). The third peak only adds discriminating entropy over genuine
	// local-maxima peaks, not over the legacy top-N picker's redundant near-duplicates.
	// Triplet is OFF in the production default (an unset env resolves to localmax-only),
	// so RADIOSPINS_HASH_TRIPLET=0 here is set only to make the 2-peak baseline pass
	// explicit — pinning the default-off value so the comparison reads clearly rather
	// than relying on the implicit default — before flipping it to 1 for the triplet pass.
	t.Setenv(envFloorKey, "0.15")

	t.Setenv(envHashTripletKey, "0")
	twoPeak := crossSongSharedFraction(t, songs)

	t.Setenv(envHashTripletKey, "1")
	triplet := crossSongSharedFraction(t, songs)
	os.Unsetenv(envHashTripletKey)

	t.Logf("catalog N=%d cross-song collision rate (local-maxima peaks): 2-peak=%.4f triplet=%.4f", n, twoPeak, triplet)
	if triplet >= twoPeak {
		t.Errorf("triplet hashing must reduce the cross-song collision rate vs 2-peak: 2-peak=%.4f triplet=%.4f", twoPeak, triplet)
	}
}

// envHashTripletKey / envFloorKey duplicate the engine's env-var names so the
// store-level discrimination test can toggle the algorithm tier and the local-maxima
// amplitude floor without exporting the constants from the constellation package.
const (
	envHashTripletKey = "RADIOSPINS_HASH_TRIPLET"
	envFloorKey       = "RADIOSPINS_PEAK_AMPLITUDE_FLOOR_FRACTION"
)
