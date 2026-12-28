package logs

import (
	// Standard Library
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	// Logr
	"github.com/go-logr/logr"
)

// setup runs Setup for one test.
//
// Parameters:
//   - t: restores the earlier loggers when the test ends
//
// Returns:
//   - the buffer that receives the log lines
func setup(t *testing.T) *strings.Builder {
	t.Helper()
	var logs strings.Builder
	previous := slog.Default()
	Setup(&logs)
	t.Cleanup(func() {
		slog.SetDefault(previous)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	})
	return &logs
}

// expectLog fails the test unless only the expected line was logged.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - logs: the buffer that received the log lines
//   - expected: the log line, without its time
func expectLog(t *testing.T, logs *strings.Builder, expected string) {
	t.Helper()
	_, line, _ := strings.Cut(strings.TrimSpace(logs.String()), ",")
	if line != expected {
		t.Errorf("expected log line %s, got %s", expected, line)
	}
}

func TestSetupWritesLiveKitLines(t *testing.T) {
	// Start with the logger that LiveKit uses
	logs := setup(t)
	logger := logr.FromSlogHandler(slog.Default().Handler())

	// Log an error
	logger.Error(errors.New("no route"), "Could not connect")

	// Check what was logged
	expectLog(t, logs, `"level":"ERROR","message":"Could not connect","error":"no route"}`)
}

func TestSetupWritesStandardLogLines(t *testing.T) {
	// Start with the logger that net/http uses
	logs := setup(t)

	// Log a warning
	log.Print("http: TLS handshake error")

	// Check what was logged
	expectLog(t, logs, `"level":"WARN","message":"http: TLS handshake error"}`)
}

func TestSetupWritesTimeInUTC(t *testing.T) {
	// Log a line
	logs := setup(t)
	slog.Info("Bridge started")

	// Read the time from the line
	var line struct {
		Time string `json:"time"`
	}
	if err := json.Unmarshal([]byte(logs.String()), &line); err != nil {
		t.Fatal(err)
	}

	// Check the time is now in UTC
	logged, err := time.Parse("2006-01-02T15:04:05.000Z", line.Time)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(logged).Abs() > time.Minute {
		t.Errorf("expected the current time in UTC, got %s", line.Time)
	}
}
