package logs

import (
	// Standard Library
	"io"
	"log/slog"

	// LiveKit
	lklogger "github.com/livekit/protocol/logger"
	lksdk "github.com/livekit/server-sdk-go/v2"

	// Logr
	"github.com/go-logr/logr"
)

// Constants
const timeLayout = "2006-01-02T15:04:05.000Z07:00"

// Setup sends every log line in the bridge to w as JSON, in the same format
// as the API, including the lines that LiveKit, pion, and net/http write.
//
// The steps are:
//  1. Write slog's lines as JSON, with UTC times and "error" for errors.
//  2. Log lines from the standard log package, such as net/http's, at WARN.
//  3. Send the LiveKit SDK's lines, which include pion's, through slog.
//
// LiveKit's warnings arrive at INFO with an error field, because its logr
// adapter has no warning level.
//
// Parameters:
//   - w: receives one JSON object per line, usually os.Stdout
func Setup(w io.Writer) {
	slog.SetDefault(slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{ReplaceAttr: formatField})))
	slog.SetLogLoggerLevel(slog.LevelWarn)
	lksdk.SetLogger(lklogger.LogRLogger(logr.FromSlogHandler(slog.Default().Handler())))
}

// formatField writes a log line's time and error fields the way the API does.
//
// Parameters:
//   - groups: the groups that hold the field, empty for a top-level field
//   - attr: one field of a log line
//
// Returns:
//   - attr, with times in UTC and logr's "err" renamed to "error"
func formatField(groups []string, attr slog.Attr) slog.Attr {
	switch {
	case len(groups) == 0 && attr.Key == slog.TimeKey:
		attr.Value = slog.StringValue(attr.Value.Time().UTC().Format(timeLayout))
	case attr.Key == "err":
		attr.Key = "error"
	}
	return attr
}
