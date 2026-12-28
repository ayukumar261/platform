package httperror

import (
	// Standard Library
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// captureLogs collects the default logger's output for one test.
//
// Parameters:
//   - t: restores the earlier logger when the test ends
//
// Returns:
//   - the buffer that receives the log lines
func captureLogs(t *testing.T) *strings.Builder {
	t.Helper()
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// send sends one request to an endpoint through Handler.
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

// expectError fails the test unless the response is the expected JSON error.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - response: the recorded response
//   - status: the HTTP status it should have
//   - code: the error code it should have
//   - message: the error message it should have
func expectError(t *testing.T, response *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()

	// Check the status
	if response.Code != status {
		t.Errorf("expected status %d, got %d", status, response.Code)
	}

	// Check the body is marked as JSON
	if contentType := response.Header().Get("Content-Type"); contentType != "application/json" {
		t.Errorf("expected JSON, got %q", contentType)
	}

	// Check the body
	expected := fmt.Sprintf(`{"error":{"code":%q,"message":%q}}`, code, message)
	if body := strings.TrimSpace(response.Body.String()); body != expected {
		t.Errorf("expected body %s, got %s", expected, body)
	}
}

// expectLog fails the test unless only the expected line was logged.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - logs: the buffer that received the log lines
//   - expected: the log line, without its time
func expectLog(t *testing.T, logs *strings.Builder, expected string) {
	t.Helper()
	_, line, _ := strings.Cut(strings.TrimSpace(logs.String()), " ")
	if line != expected {
		t.Errorf("expected log line %q, got %q", expected, line)
	}
}

func TestHandlerSendsAndLogsRejection(t *testing.T) {
	// Start with an endpoint that rejects the request
	endpoint := func(w http.ResponseWriter, _ *http.Request) error {
		w.Header().Set("WWW-Authenticate", "Bearer")
		return Unauthorized("unauthorized", "Provide a valid bearer token.")
	}

	// Send a request
	logs := captureLogs(t)
	response := send(endpoint)

	// Check the error was sent
	expectError(t, response, http.StatusUnauthorized, "unauthorized", "Provide a valid bearer token.")

	// Check the endpoint's header was sent
	if header := response.Header().Get("WWW-Authenticate"); header != "Bearer" {
		t.Errorf("expected header Bearer, got %q", header)
	}

	// Check the rejection was logged
	expectLog(t, logs, `level=WARN msg="Request rejected"`)
}

func TestHandlerHidesUnexpectedErrors(t *testing.T) {
	// Start with an endpoint that fails
	endpoint := func(http.ResponseWriter, *http.Request) error {
		return errors.New("private detail")
	}

	// Send a request
	logs := captureLogs(t)
	response := send(endpoint)

	// Check a generic error was sent
	expectError(t, response, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.")

	// Check the failure was logged
	expectLog(t, logs, `level=ERROR msg="Request failed"`)
}

func TestHandlerLeavesSuccessAlone(t *testing.T) {
	// Start with an endpoint that succeeds
	endpoint := func(w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusAccepted)
		return nil
	}

	// Send a request
	logs := captureLogs(t)
	response := send(endpoint)

	// Check the response is the same
	if response.Code != http.StatusAccepted || response.Body.Len() != 0 {
		t.Errorf("expected an empty 202, got %d %q", response.Code, response.Body)
	}

	// Check nothing was logged
	expectLog(t, logs, "")
}

func TestWithCauseKeepsCause(t *testing.T) {
	// Start with the cause of an error
	cause := errors.New("signature mismatch")

	// Add the cause to the error
	err := Unauthorized("invalid_webhook", "Sign the webhook.").WithCause(cause)

	// Check the error has the cause
	if !errors.Is(err, cause) {
		t.Errorf("expected %v underneath, got %v", cause, err)
	}
}
