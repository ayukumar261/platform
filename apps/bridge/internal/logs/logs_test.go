package logs

import (
	// Standard Library
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"os"
	"testing"

	// Logr
	"github.com/go-logr/logr"
)

// readEntries decodes each JSON log line that a test wrote.
//
// Parameters:
//   - t: fails the test if a line is not JSON
//   - logs: the buffer that received the log lines
//
// Returns:
//   - one map per log line, in the order they were written
func readEntries(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	var entries []map[string]any
	decoder := json.NewDecoder(logs)
	for decoder.More() {
		var entry map[string]any
		if err := decoder.Decode(&entry); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func TestSetupWritesLibraryLinesAsJSON(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	Setup(&logs)
	t.Cleanup(func() {
		slog.SetDefault(previous)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	})

	// Write the way LiveKit's logr adapter and net/http do
	logr.FromSlogHandler(slog.Default().Handler()).Error(errors.New("no route"), "Could not connect")
	log.Print("http: TLS handshake error")

	entries := readEntries(t, &logs)
	if len(entries) != 2 {
		t.Fatalf("expected two JSON lines, got %v", entries)
	}
	if entries[0]["level"] != "ERROR" || entries[0]["error"] != "no route" {
		t.Fatalf("expected logr's error under error, got %v", entries[0])
	}
	if stamp, _ := entries[0]["time"].(string); len(stamp) != len("2026-01-02T15:04:05.000Z") || stamp[len(stamp)-1] != 'Z' {
		t.Fatalf("expected a UTC time with milliseconds, got %v", entries[0]["time"])
	}
	if entries[1]["level"] != "WARN" || entries[1]["message"] != "http: TLS handshake error" {
		t.Fatalf("expected the standard log line at WARN, got %v", entries[1])
	}
}
