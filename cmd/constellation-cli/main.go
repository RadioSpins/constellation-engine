package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/fernandoania/constellation-engine/constellation"
	"github.com/fernandoania/constellation-engine/store"

	_ "github.com/mattn/go-sqlite3"
)

const wavHeaderSize = 44

func main() {
	if len(os.Args) < 2 {
		writeError("usage: constellation-cli <migrate|index|match> [flags]")
		os.Exit(1)
	}

	subcommand := os.Args[1]

	switch subcommand {
	case "migrate":
		runMigrate(os.Args[2:])
	case "index":
		runIndex(os.Args[2:])
	case "match":
		runMatch(os.Args[2:])
	default:
		writeError(fmt.Sprintf("unknown subcommand: %s", subcommand))
		os.Exit(1)
	}
}

func runMigrate(args []string) {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dbPath := fs.String("db", "", "path to SQLite database")
	if err := fs.Parse(args); err != nil {
		writeError(err.Error())
		os.Exit(1)
	}
	if *dbPath == "" {
		writeError("--db is required")
		os.Exit(1)
	}

	db, err := sql.Open("sqlite3", *dbPath)
	if err != nil {
		writeError(fmt.Sprintf("open db: %v", err))
		os.Exit(1)
	}
	defer db.Close()

	if err := store.Migrate(db); err != nil {
		writeError(fmt.Sprintf("migrate: %v", err))
		os.Exit(1)
	}

	writeJSON(map[string]interface{}{
		"status": "ok",
	})
}

func runIndex(args []string) {
	fs := flag.NewFlagSet("index", flag.ContinueOnError)
	dbPath := fs.String("db", "", "path to SQLite database")
	songID := fs.String("song-id", "", "unique song identifier")
	audioPath := fs.String("audio", "", "path to WAV audio file")
	if err := fs.Parse(args); err != nil {
		writeError(err.Error())
		os.Exit(1)
	}
	if *dbPath == "" || *songID == "" || *audioPath == "" {
		writeError("--db, --song-id, and --audio are required")
		os.Exit(1)
	}

	db, err := sql.Open("sqlite3", *dbPath)
	if err != nil {
		writeError(fmt.Sprintf("open db: %v", err))
		os.Exit(1)
	}
	defer db.Close()

	wavData, err := readWAVPCM(*audioPath)
	if err != nil {
		writeError(err.Error())
		os.Exit(1)
	}

	s := store.NewSQLiteStore(db)
	n, err := constellation.IndexSong(s, *songID, wavData)
	if err != nil {
		writeError(fmt.Sprintf("index: %v", err))
		os.Exit(1)
	}

	writeJSON(map[string]interface{}{
		"status":     "ok",
		"song_id":    *songID,
		"hash_count": n,
	})
}

func runMatch(args []string) {
	fs := flag.NewFlagSet("match", flag.ContinueOnError)
	dbPath := fs.String("db", "", "path to SQLite database")
	audioPath := fs.String("audio", "", "path to WAV audio file")
	threshold := fs.Float64("threshold", 0.1, "minimum confidence threshold")
	if err := fs.Parse(args); err != nil {
		writeError(err.Error())
		os.Exit(1)
	}
	if *dbPath == "" || *audioPath == "" {
		writeError("--db and --audio are required")
		os.Exit(1)
	}

	db, err := sql.Open("sqlite3", *dbPath)
	if err != nil {
		writeError(fmt.Sprintf("open db: %v", err))
		os.Exit(1)
	}
	defer db.Close()

	wavData, err := readWAVPCM(*audioPath)
	if err != nil {
		writeError(err.Error())
		os.Exit(1)
	}

	s := store.NewSQLiteStore(db)
	result, err := constellation.Match(s, wavData)
	if err != nil {
		writeError(fmt.Sprintf("match: %v", err))
		os.Exit(1)
	}

	if result == nil || result.Confidence < *threshold {
		writeJSON(map[string]interface{}{
			"status": "not_found",
		})
		return
	}

	writeJSON(map[string]interface{}{
		"status":     "found",
		"song_id":    result.SongID,
		"confidence": result.Confidence,
	})
}

// readWAVPCM reads a WAV file and returns the raw PCM data (skipping the 44-byte header).
func readWAVPCM(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if len(data) <= wavHeaderSize {
		return nil, fmt.Errorf("WAV file too small: %d bytes", len(data))
	}
	return data[wavHeaderSize:], nil
}

func writeJSON(v interface{}) {
	enc := json.NewEncoder(os.Stdout)
	enc.Encode(v)
}

func writeError(msg string) {
	writeJSON(map[string]interface{}{
		"status":  "error",
		"message": msg,
	})
}
