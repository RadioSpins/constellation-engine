//go:build integration

package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// makeSyntheticWAV creates a minimal WAV file with a 44-byte header
// and PCM data large enough for constellation analysis.
func makeSyntheticWAV(t *testing.T, dir string, name string) string {
	t.Helper()

	// Generate enough PCM data for multiple hashes.
	// bytesPerFrame = 4096, step = 2048, we want ~10 hashes.
	// totalBytes = 4096 + 9*2048 = 22528 PCM bytes
	pcmSize := 22528
	sampleRate := uint32(44100)
	numChannels := uint16(1)
	bitsPerSample := uint16(16)
	byteRate := sampleRate * uint32(numChannels) * uint32(bitsPerSample/8)
	blockAlign := numChannels * bitsPerSample / 8

	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+pcmSize))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16) // chunk size
	binary.LittleEndian.PutUint16(header[20:22], 1)  // PCM
	binary.LittleEndian.PutUint16(header[22:24], numChannels)
	binary.LittleEndian.PutUint32(header[24:28], sampleRate)
	binary.LittleEndian.PutUint32(header[28:32], byteRate)
	binary.LittleEndian.PutUint16(header[32:34], blockAlign)
	binary.LittleEndian.PutUint16(header[34:36], bitsPerSample)
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], uint32(pcmSize))

	pcm := make([]byte, pcmSize)
	for i := range pcm {
		pcm[i] = byte((i * 7) % 256) // deterministic non-zero pattern
	}

	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	f.Write(header)
	f.Write(pcm)
	return path
}

func TestCLI_MigrateIndexMatch(t *testing.T) {
	// Build the binary.
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "constellation-cli")
	build := exec.Command("go", "build", "-o", binPath, ".")
	build.Dir = filepath.Join(findModuleRoot(t), "cmd", "constellation-cli")
	build.Env = append(os.Environ(), "CGO_ENABLED=1")
	out, err := build.CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	dbPath := filepath.Join(tmpDir, "test.db")
	wavPath := makeSyntheticWAV(t, tmpDir, "test.wav")

	// Step 1: migrate
	migrateOut := runCLI(t, binPath, "migrate", "--db", dbPath)
	var migrateResp map[string]interface{}
	if err := json.Unmarshal(migrateOut, &migrateResp); err != nil {
		t.Fatalf("parse migrate response: %v\nraw: %s", err, migrateOut)
	}
	if migrateResp["status"] != "ok" {
		t.Fatalf("migrate failed: %s", migrateOut)
	}

	// Step 2: index
	indexOut := runCLI(t, binPath, "index", "--db", dbPath, "--song-id", "test-song", "--audio", wavPath)
	var indexResp map[string]interface{}
	if err := json.Unmarshal(indexOut, &indexResp); err != nil {
		t.Fatalf("parse index response: %v\nraw: %s", err, indexOut)
	}
	if indexResp["status"] != "ok" {
		t.Fatalf("index failed: %s", indexOut)
	}
	hashCount, ok := indexResp["hash_count"].(float64)
	if !ok || hashCount == 0 {
		t.Fatalf("expected non-zero hash_count, got: %v", indexResp["hash_count"])
	}

	// Step 3: match (same WAV should yield high confidence)
	matchOut := runCLI(t, binPath, "match", "--db", dbPath, "--audio", wavPath)
	var matchResp map[string]interface{}
	if err := json.Unmarshal(matchOut, &matchResp); err != nil {
		t.Fatalf("parse match response: %v\nraw: %s", err, matchOut)
	}
	if matchResp["status"] != "found" {
		t.Fatalf("expected found, got: %s", matchOut)
	}
	confidence, ok := matchResp["confidence"].(float64)
	if !ok {
		t.Fatalf("missing confidence field")
	}
	if confidence < 0.5 {
		t.Errorf("expected confidence > 0.5, got %f", confidence)
	}
	if matchResp["song_id"] != "test-song" {
		t.Errorf("expected song_id test-song, got %v", matchResp["song_id"])
	}
}

func runCLI(t *testing.T, bin string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(bin, args...)
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("CLI %v exited %d: stdout=%s stderr=%s", args, exitErr.ExitCode(), out, exitErr.Stderr)
		}
		t.Fatalf("CLI %v: %v", args, err)
	}
	return out
}

func findModuleRoot(t *testing.T) string {
	t.Helper()
	// Walk up from the test file to find go.mod.
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not find module root")
		}
		dir = parent
	}
}
