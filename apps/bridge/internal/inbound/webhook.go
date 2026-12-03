package inbound

import (
	// Standard Library
	"net/http"
	"strings"

	// Internal
	"bridge/internal/httperror"
	"bridge/internal/telephony"

	// LiveKit
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
)

// Webhook handles LiveKit's webhooks, and calls answer for each phone call
// that the dispatch rule places in a room.
//
// answer must return quickly, because LiveKit waits for the response.
// httperror.Handler sends and logs every rejection, with the reason that the
// signature check failed.
//
// Parameters:
//   - keys: the LiveKit API keys that sign the webhooks
//   - answer: starts answering one call in the background
//
// Returns:
//   - a handler that rejects other methods and webhooks without a valid signature
func Webhook(keys auth.KeyProvider, answer func(telephony.InboundRequest)) http.Handler {
	return httperror.Handler(func(w http.ResponseWriter, r *http.Request) error {
		// Accept only webhook deliveries
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			return httperror.MethodNotAllowed("method_not_allowed", "Use POST to deliver a webhook.")
		}

		// Check that LiveKit signed the event
		event, err := webhook.ReceiveWebhookEvent(r, keys)
		if err != nil {
			return httperror.Unauthorized("invalid_webhook", "Sign the webhook with this bridge's LiveKit API key.").WithCause(err)
		}

		// Answer a phone that joins one of our rooms
		room := event.GetRoom().GetName()
		participant := event.GetParticipant()
		if event.GetEvent() == webhook.EventParticipantJoined &&
			participant.GetKind() == livekit.ParticipantInfo_SIP &&
			strings.HasPrefix(room, roomPrefix) {
			answer(telephony.InboundRequest{RoomName: room, ParticipantIdentity: participant.GetIdentity()})
		}
		return nil
	})
}
