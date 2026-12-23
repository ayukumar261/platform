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
	"slices"
	"strings"

	// Internal
	"bridge/internal/httperror"
	"bridge/internal/telephony"

	// UUID
	"github.com/google/uuid"
)

// Configuration
var phonePattern = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

type Request struct {
	RoomName        string
	From            string
	To              string
	Carrier         string
	Provider        string
	ProviderAgentID string
}

type Handler struct {
	running  context.Context
	token    [32]byte
	provider string
	dial     func(Request)
}

// NewHandler prepares the private POST /call endpoint without placing a call.
//
// dial must return quickly, because the Express API waits for the response.
//
// Parameters:
//   - running: makes the handler refuse new calls once it is cancelled
//   - token: the shared BRIDGE_API_TOKEN supplied by the Express API
//   - provider: the only agent provider that calls may use, such as "cartesia"
//   - dial: starts one call in the background
//
// Returns:
//   - a handler that passes each accepted call to dial
func NewHandler(running context.Context, token, provider string, dial func(Request)) *Handler {
	return &Handler{running: running, token: sha256.Sum256([]byte(token)), provider: provider, dial: dial}
}

// ServeHTTP validates a request, starts its call, and returns HTTP 202.
//
// Acceptance means that work was scheduled in this process, not that the phone
// answered. A process restart loses this work. The caller chooses the call ID,
// which the bridge's logs and events use. Each POST starts a new call, even with
// a repeated ID, so callers must not automatically retry a request after an
// ambiguous timeout. httperror.Handler sends and logs every rejection.
//
// Parameters:
//   - w: receives HTTP 202 with no body, or an error envelope
//   - r: an authenticated POST /call request
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	httperror.Handler(h.accept).ServeHTTP(w, r)
}

// accept validates a request, starts its call, and replies with HTTP 202.
//
// Parameters:
//   - w: receives HTTP 202 with no body once the call is scheduled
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
	if subtle.ConstantTimeCompare(supplied[:], h.token[:]) != 1 {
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
		CallID          string `json:"callId"`
		From            string `json:"from"`
		To              string `json:"to"`
		Carrier         string `json:"carrier"`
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
		return httperror.BadRequest("invalid_request", "Provide one JSON object containing only callId, from, to, carrier, provider, and providerAgentId.")
	}

	// Require a call ID
	if uuid.Validate(body.CallID) != nil {
		return httperror.BadRequest("invalid_call_id", "Provide callId as a UUID.")
	}

	// Check phone numbers before starting anything
	if !phonePattern.MatchString(body.From) {
		return httperror.BadRequest("invalid_phone_number", "Provide from in international format, such as +15551234567.")
	}
	if !phonePattern.MatchString(body.To) {
		return httperror.BadRequest("invalid_phone_number", "Provide to in international format, such as +15551234567.")
	}

	// Require a known carrier
	if !slices.Contains(carriers, body.Carrier) {
		return httperror.BadRequest("unknown_carrier", fmt.Sprintf("Set carrier to one of: %s.", strings.Join(carriers, ", ")))
	}

	// Require the agent that talks on the call
	if strings.TrimSpace(body.Provider) == "" || strings.TrimSpace(body.ProviderAgentID) == "" {
		return httperror.BadRequest("invalid_agent", "Provide provider and providerAgentId.")
	}
	if body.Provider != h.provider {
		return httperror.BadRequest("unknown_provider", fmt.Sprintf("Set provider to %q.", h.provider))
	}

	// Refuse new calls once the bridge is stopping
	if h.running.Err() != nil {
		return httperror.ServiceUnavailable("bridge_unavailable", "The bridge is stopping.")
	}

	// Start the call
	h.dial(Request{RoomName: telephony.RoomName(body.To, body.CallID), From: body.From, To: body.To, Carrier: body.Carrier, Provider: body.Provider, ProviderAgentID: body.ProviderAgentID})
	w.WriteHeader(http.StatusAccepted)
	return nil
}
