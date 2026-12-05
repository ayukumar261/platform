package outbound

import (
	// Standard Library
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"sync"

	// Internal
	"bridge/internal/httperror"
	"bridge/internal/telephony"
)

// Configuration
var phonePattern = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

type Request struct {
	RoomName        string
	To              string
	Provider        string
	ProviderAgentID string
}

type Handler struct {
	running  context.Context
	token    [32]byte
	enabled  bool
	provider string
	dial     func(context.Context, Request)
	mu       sync.Mutex
	closing  bool
	calls    sync.WaitGroup
}

// NewHandler prepares the private POST /call endpoint without placing a call.
//
// Parameters:
//   - running: ends active calls when the bridge shuts down
//   - token: the shared BRIDGE_API_TOKEN supplied by the Express API
//   - provider: the only agent provider that calls may use, such as "cartesia"
//   - dial: runs one call until it finishes, and observes running's cancellation
//
// Returns:
//   - a handler whose accepted calls outlive the HTTP requests that started them
func NewHandler(running context.Context, token, provider string, dial func(context.Context, Request)) *Handler {
	return &Handler{running: running, token: sha256.Sum256([]byte(token)), enabled: token != "", provider: provider, dial: dial}
}

// ServeHTTP validates a request, starts its call, and returns HTTP 202.
//
// Acceptance means that work was scheduled in this process, not that the phone
// answered. A process restart loses this work. Each POST starts a new call;
// callers must not automatically retry a request after an ambiguous timeout.
// httperror.Handler sends and logs every rejection.
//
// Parameters:
//   - w: receives HTTP 202 with the call ID, or an error envelope
//   - r: an authenticated POST /call request
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	httperror.Handler(h.accept).ServeHTTP(w, r)
}

// accept validates a request, starts its call, and replies with HTTP 202.
//
// Parameters:
//   - w: receives HTTP 202 with the call ID once the call is scheduled
//   - r: the POST /call request to check
//
// Returns:
//   - nil once the call is scheduled and the reply is written
//   - an *httperror.Error naming why the request was rejected
func (h *Handler) accept(w http.ResponseWriter, r *http.Request) error {
	// Accept only call creation requests
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		return httperror.MethodNotAllowed("method_not_allowed", "Use POST to request a call.")
	}

	// Authenticate before reading the body
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		w.Header().Set("WWW-Authenticate", "Bearer")
		return httperror.Unauthorized("unauthorized", "Provide a valid bearer token.")
	}
	supplied := sha256.Sum256([]byte(parts[1]))
	if !h.enabled || subtle.ConstantTimeCompare(supplied[:], h.token[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		return httperror.Unauthorized("unauthorized", "Provide a valid bearer token.")
	}

	// Require an uncompressed JSON body
	mediaType, parameters, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	encoding := r.Header.Get("Content-Encoding")
	charset := parameters["charset"]
	if err != nil || mediaType != "application/json" ||
		(charset != "" && !strings.EqualFold(charset, "utf-8")) ||
		(encoding != "" && !strings.EqualFold(encoding, "identity")) {
		return httperror.UnsupportedMediaType("unsupported_media_type", "Send uncompressed JSON encoded as UTF-8.")
	}

	// Decode one small request without accepting unknown fields
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body struct {
		To              string `json:"to"`
		Provider        string `json:"provider"`
		ProviderAgentID string `json:"providerAgentId"`
	}
	err = decoder.Decode(&body)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); trailing != io.EOF {
			if trailing == nil {
				trailing = errors.New("multiple JSON values")
			}
			err = trailing
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return httperror.PayloadTooLarge("payload_too_large", "Keep the request body within 4 KB.")
		}
		return httperror.BadRequest("invalid_request", "Provide one JSON object containing only to, provider, and providerAgentId.")
	}

	// Check the destination before starting any work
	if !phonePattern.MatchString(body.To) {
		return httperror.BadRequest("invalid_phone_number", "Provide to in international format, such as +15551234567.")
	}

	// Require the agent that talks on the call
	if strings.TrimSpace(body.Provider) == "" || strings.TrimSpace(body.ProviderAgentID) == "" {
		return httperror.BadRequest("invalid_agent", "Provide provider and providerAgentId.")
	}
	if body.Provider != h.provider {
		return httperror.BadRequest("unknown_provider", fmt.Sprintf("Set provider to %q.", h.provider))
	}

	// Register the call before replying or allowing shutdown to wait
	request := Request{RoomName: telephony.RoomName(body.To), To: body.To, Provider: body.Provider, ProviderAgentID: body.ProviderAgentID}
	h.mu.Lock()
	if h.closing || h.running.Err() != nil {
		h.mu.Unlock()
		return httperror.ServiceUnavailable("bridge_unavailable", "The bridge is stopping.")
	}
	h.calls.Go(func() { h.dial(h.running, request) })
	h.mu.Unlock()

	// Return the call ID that the bridge's logs and events use
	writeJSON(w, http.StatusAccepted, map[string]string{"callId": telephony.CallID(request.RoomName)})
	return nil
}

// Shutdown stops accepting calls and waits for accepted calls to finish.
// Cancel the context passed to NewHandler first to interrupt active calls.
func (h *Handler) Shutdown() {
	h.mu.Lock()
	h.closing = true
	h.mu.Unlock()
	h.calls.Wait()
}

// writeJSON sets the status and content type before encoding the response.
//
// Parameters:
//   - w: receives the response
//   - status: the HTTP status code
//   - body: the value to encode as JSON
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
