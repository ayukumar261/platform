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

// Setup sends every log line in the bridge to w as JSON, in the same format
// as the API, including the lines that LiveKit, pion, and net/http write.
//
// The steps are:
//  1. Write slog's lines as JSON, with UTC times, "message", and "error".
//  2. Log lines from the standard log package, such as net/http's, at WARN.
//  3. Send the LiveKit SDK's lines, which include pion's, through slog.
//
// LiveKit's warnings arrive at INFO with an error field, because its logr
// adapter has no warning level.
//
// Parameters:
//   - w: receives one JSON object per line, usually os.Stdout
func Setup(w io.Writer) {
	options := &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, field slog.Attr) slog.Attr {
			// Write the time in UTC
			if len(groups) == 0 && field.Key == slog.TimeKey {
				field.Value = slog.StringValue(field.Value.Time().UTC().Format("2006-01-02T15:04:05.000Z"))
			}

			// Rename "msg" to "message"
			if len(groups) == 0 && field.Key == slog.MessageKey {
				field.Key = "message"
			}

			// Rename "err" to "error"
			if field.Key == "err" {
				field.Key = "error"
			}
			return field
		},
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(w, options)))
	slog.SetLogLoggerLevel(slog.LevelWarn)
	lksdk.SetLogger(lklogger.LogRLogger(logr.FromSlogHandler(slog.Default().Handler())))
}
