package constellation

import (
	"testing"
)

func TestExtractHashes_emptyData(t *testing.T) {
	_, err := ExtractHashes(nil)
	if err == nil {
		t.Fatal("expected error for empty data")
	}
}

func TestExtractHashes_tooShort(t *testing.T) {
	data := make([]byte, 10)
	_, err := ExtractHashes(data)
	if err == nil {
		t.Fatal("expected error for data shorter than WAV header")
	}
}

func TestExtractHashes_deterministic(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	h1, err := ExtractHashes(wav)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := ExtractHashes(wav)
	if err != nil {
		t.Fatal(err)
	}
	if len(h1) != len(h2) {
		t.Fatalf("different hash counts: %d vs %d", len(h1), len(h2))
	}
	for i := range h1 {
		if h1[i].AnchorFrame != h2[i].AnchorFrame {
			t.Fatalf("hash %d AnchorFrame differs", i)
		}
		for j := range h1[i].Bytes {
			if h1[i].Bytes[j] != h2[i].Bytes[j] {
				t.Fatalf("hash %d bytes differ", i)
			}
		}
	}
}

func TestExtractHashes_nonEmpty(t *testing.T) {
	wav := generateSineWAV(1000, 1.0, 44100)
	hashes, err := ExtractHashes(wav)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hashes) == 0 {
		t.Fatal("expected non-empty hashes")
	}
}
