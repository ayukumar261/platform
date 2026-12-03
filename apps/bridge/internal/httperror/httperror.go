package httperror

import (
	// Standard Library
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
)

type Error struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

// BadRequest reports a request whose body or fields are invalid.
//
// Parameters:
//   - code: the machine-readable error code, such as "invalid_agent"
//   - message: tells the caller how to fix the request
//
// Returns:
//   - an HTTP 400 error
func BadRequest(code, message string) *Error {
	return &Error{Status: http.StatusBadRequest, Code: code, Message: message}
}

// Unauthorized reports a request without valid credentials.
//
// Parameters:
//   - code: the machine-readable error code, such as "unauthorized"
//   - message: tells the caller which credentials to send
//
// Returns:
//   - an HTTP 401 error
func Unauthorized(code, message string) *Error {
	return &Error{Status: http.StatusUnauthorized, Code: code, Message: message}
}

// NotFound reports a request for an endpoint that does not exist.
//
// Parameters:
//   - code: the machine-readable error code, such as "not_found"
//   - message: tells the caller that the endpoint does not exist
//
// Returns:
//   - an HTTP 404 error
func NotFound(code, message string) *Error {
	return &Error{Status: http.StatusNotFound, Code: code, Message: message}
}

// MethodNotAllowed reports a request that uses the wrong HTTP method.
//
// Parameters:
//   - code: the machine-readable error code, such as "method_not_allowed"
//   - message: tells the caller which method to use
//
// Returns:
//   - an HTTP 405 error
func MethodNotAllowed(code, message string) *Error {
	return &Error{Status: http.StatusMethodNotAllowed, Code: code, Message: message}
}

// PayloadTooLarge reports a request body over the size limit.
//
// Parameters:
//   - code: the machine-readable error code, such as "payload_too_large"
//   - message: tells the caller the size limit
//
// Returns:
//   - an HTTP 413 error
func PayloadTooLarge(code, message string) *Error {
	return &Error{Status: http.StatusRequestEntityTooLarge, Code: code, Message: message}
}

// UnsupportedMediaType reports a request body in a format the endpoint rejects.
//
// Parameters:
//   - code: the machine-readable error code, such as "unsupported_media_type"
//   - message: tells the caller which format to send
//
// Returns:
//   - an HTTP 415 error
func UnsupportedMediaType(code, message string) *Error {
	return &Error{Status: http.StatusUnsupportedMediaType, Code: code, Message: message}
}

// ServiceUnavailable reports a request the bridge cannot take right now.
//
// Parameters:
//   - code: the machine-readable error code, such as "bridge_unavailable"
//   - message: tells the caller why the bridge is unavailable
//
// Returns:
//   - an HTTP 503 error
func ServiceUnavailable(code, message string) *Error {
	return &Error{Status: http.StatusServiceUnavailable, Code: code, Message: message}
}

// WithCause keeps the failure underneath e, which is logged but never sent.
//
// Parameters:
//   - cause: the failure that led to e
//
// Returns:
//   - e, so that the call can be chained onto a constructor
func (e *Error) WithCause(cause error) *Error {
	e.Cause = cause
	return e
}

// Error describes e in wrapped errors.
//
// Returns:
//   - the error code and message
func (e *Error) Error() string {
	return e.Code + ": " + e.Message
}

// Unwrap lets errors.Is and errors.As reach e's cause.
//
// Returns:
//   - the cause, or nil if there is none
func (e *Error) Unwrap() error {
	return e.Cause
}

// Handler runs serve, and sends and logs any error it returns, the way the
// API's errorHandler does.
//
// The steps are:
//  1. Run serve, which writes its own response when it succeeds.
//  2. Send an *Error's status, code, and message as the JSON error envelope.
//  3. Send any other error as a generic HTTP 500, without its message.
//  4. Log "Request rejected" at WARN, or "Request failed" at ERROR for a 5xx.
//
// The log line names the method, path, status, code, sender, and cause, so
// that one search covers every endpoint. Headers that serve sets before it
// returns an error, such as WWW-Authenticate, are sent with the envelope.
//
// Parameters:
//   - serve: handles one request, and returns an error instead of writing one
//
// Returns:
//   - a handler that sends and logs serve's errors
func Handler(serve func(http.ResponseWriter, *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := serve(w, r)
		if err == nil {
			return
		}

		// Hide unexpected errors behind a generic HTTP 500
		var known *Error
		if !errors.As(err, &known) {
			known = &Error{Status: http.StatusInternalServerError, Code: "internal_error", Message: "An unexpected error occurred.", Cause: err}
		}

		// Log the sender's address without its port, as the API does
		remote, _, splitErr := net.SplitHostPort(r.RemoteAddr)
		if splitErr != nil {
			remote = r.RemoteAddr
		}

		level, message := slog.LevelWarn, "Request rejected"
		if known.Status >= http.StatusInternalServerError {
			level, message = slog.LevelError, "Request failed"
		}
		fields := []any{"method", r.Method, "path", r.URL.Path, "status", known.Status, "code", known.Code, "remote", remote}
		if known.Cause != nil {
			fields = append(fields, "error", known.Cause)
		}
		slog.Log(r.Context(), level, message, fields...)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(known.Status)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": known.Code, "message": known.Message}})
	})
}
