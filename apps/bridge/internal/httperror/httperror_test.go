package httperror

import (
	// Standard Library
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// captureLogs collects the default logger's JSON output for one test.
//
// Parameters:
//   - t: restores the earlier logger when the test ends
//
// Returns:
//   - the buffer that receives the log lines
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// send sends one POST /call request through Handler.
//
// Parameters:
//   - endpoint: the endpoint under test
//
// Returns:
//   - the recorded response
func send(endpoint func(http.ResponseWriter, *http.Request) error) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	Handler(endpoint).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/call", nil))
	return response
}

// readEnvelope decodes the JSON error envelope from a response.
//
// Parameters:
//   - t: fails the test if the body is not an error envelope
//   - response: the recorded response
//
// Returns:
//   - the error code
//   - the error message
func readEnvelope(t *testing.T, response *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected an error envelope, got %q", response.Body)
	}
	return body.Error.Code, body.Error.Message
}

// readEntry decodes the single JSON log line that a test wrote.
//
// Parameters:
//   - t: fails the test unless exactly one JSON line was written
//   - logs: the buffer that received the log line
//
// Returns:
//   - the log line's fields
func readEntry(t *testing.T, logs *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected one log line, got %q", logs)
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestHandlerSendsAndLogsRejection(t *testing.T) {
	logs := captureLogs(t)

	response := send(func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("WWW-Authenticate", "Bearer")
		return Unauthorized("unauthorized", "Provide a valid bearer token.")
	})

	if response.Code != http.StatusUnauthorized || response.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatalf("expected 401 with WWW-Authenticate, got %d %v", response.Code, response.Header())
	}
	if code, message := readEnvelope(t, response); code != "unauthorized" || message != "Provide a valid bearer token." {
		t.Fatalf("unexpected envelope %q %q", code, message)
	}
	entry := readEntry(t, logs)
	if entry["level"] != "WARN" || entry["msg"] != "Request rejected" || entry["path"] != "/call" || entry["code"] != "unauthorized" {
		t.Fatalf("unexpected log line %v", entry)
	}
}

func TestHandlerLogsCause(t *testing.T) {
	logs := captureLogs(t)

	send(func(http.ResponseWriter, *http.Request) error {
		return Unauthorized("invalid_webhook", "Sign the webhook.").WithCause(errors.New("signature mismatch"))
	})

	if entry := readEntry(t, logs); entry["error"] != "signature mismatch" {
		t.Fatalf("expected the cause in the log line, got %v", entry)
	}
}

func TestHandlerHidesUnexpectedErrors(t *testing.T) {
	logs := captureLogs(t)

	response := send(func(http.ResponseWriter, *http.Request) error {
		return errors.New("private detail")
	})

	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "private detail") {
		t.Fatalf("expected a generic 500, got %d %q", response.Code, response.Body)
	}
	if code, _ := readEnvelope(t, response); code != "internal_error" {
		t.Fatalf("expected internal_error, got %q", code)
	}
	entry := readEntry(t, logs)
	if entry["level"] != "ERROR" || entry["msg"] != "Request failed" || entry["error"] != "private detail" {
		t.Fatalf("unexpected log line %v", entry)
	}
}

func TestHandlerLeavesSuccessAlone(t *testing.T) {
	logs := captureLogs(t)

	response := send(func(w http.ResponseWriter, r *http.Request) error {
		w.WriteHeader(http.StatusAccepted)
		return nil
	})

	if response.Code != http.StatusAccepted || logs.Len() != 0 {
		t.Fatalf("expected 202 with no log line, got %d %q", response.Code, logs)
	}
}
