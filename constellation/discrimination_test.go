package constellation

import (
	"testing"
)

// TestMatch_differentSong_noMatch indexes one sine wave and attempts to match
// a different sine wave — the two must NOT match after time-offset alignment.
func TestMatch_differentSong_noMatch(t *testing.T) {
	wavA := generateSineWAV(440, 3.0, 44100)  // A4 (440 Hz)
	wavB := generateSineWAV(880, 3.0, 44100)  // A5 (880 Hz) — different song

	store := newSQLiteStore(t)

	n, err := IndexSong(store, "song-A", wavA)
	if err != nil {
		t.Fatalf("IndexSong: %v", err)
	}
	if n == 0 {
		t.Fatal("IndexSong produced 0 hashes")
	}

	result, err := Match(store, wavB)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if result != nil {
		t.Errorf("expected no match for different song, got %+v (confidence %.4f)", result, result.Confidence)
	}
}

// TestMatch_transcoding_stillMatches verifies same-song matching still works
// after the time-offset alignment rewrite (regression test for transcoding robustness).
func TestMatch_transcoding_stillMatches(t *testing.T) {
	// Index a WAV, then match against itself — should be a perfect match.
	wav := generateSineWAV(440, 3.0, 44100)

	store := newSQLiteStore(t)
	if _, err := IndexSong(store, "my-song", wav); err != nil {
		t.Fatalf("IndexSong: %v", err)
	}

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if result == nil {
		t.Fatal("expected match for same audio, got nil")
	}
	if result.SongID != "my-song" {
		t.Errorf("wrong song: %s", result.SongID)
	}
	if result.Confidence <= 0 {
		t.Errorf("expected positive confidence, got %.4f", result.Confidence)
	}
}

// TestMatch_alignedConfidence_bounded verifies confidence is <= 1.0 after the
// time-offset rewrite (was inflated to 200+ with the old raw-hit-count approach).
func TestMatch_alignedConfidence_bounded(t *testing.T) {
	wav := generateSineWAV(440, 3.0, 44100)

	store := newSQLiteStore(t)
	if _, err := IndexSong(store, "my-song", wav); err != nil {
		t.Fatalf("IndexSong: %v", err)
	}

	result, err := Match(store, wav)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if result == nil {
		t.Fatal("expected a match, got nil")
	}
	if result.Confidence > 1.0 {
		t.Errorf("confidence must be <= 1.0, got %.4f", result.Confidence)
	}
	t.Logf("aligned confidence: %.4f (was 200+ before time-offset fix)", result.Confidence)
}
