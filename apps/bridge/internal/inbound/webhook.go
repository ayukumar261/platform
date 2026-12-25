package inbound

import (
	// Standard Library
	"net/http"
	"sync"

	// Internal
	"bridge/internal/httperror"
	"bridge/internal/telephony"

	// LiveKit
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/utils"
	"github.com/livekit/protocol/webhook"
)

// Constants
const recentWebhooks = 1024

// Webhook handles LiveKit's webhooks. It calls answer for each phone call that
// the dispatch rule places in a room, and ignores every other webhook.
//
// answer must return quickly, because LiveKit waits for the response. LiveKit
// delivers a webhook again if a delivery fails, so a call is answered only
// once. httperror.Handler sends and logs every rejection, with the reason that
// the signature check failed.
//
// Parameters:
//   - keys: the LiveKit API keys that sign the webhooks
//   - answer: starts answering one call in the background
//
// Returns:
//   - a handler that rejects other methods and webhooks without a valid signature
func Webhook(keys auth.KeyProvider, answer func(telephony.InboundRequest)) http.Handler {
	var answeredMu sync.Mutex
	answered := utils.NewDedupedSlice[string](recentWebhooks)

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

		// Ignore everything but a participant that the dispatch rule placed in a call's room
		participant := event.GetParticipant()
		if event.GetEvent() != webhook.EventParticipantJoined ||
			participant.GetKind() != livekit.ParticipantInfo_SIP ||
			participant.GetAttributes()[livekit.AttrSIPDispatchRuleID] == "" ||
			telephony.CallID(event.GetRoom().GetName()) == "" {
			return nil
		}

		// Skip a webhook that LiveKit delivers again
		answeredMu.Lock()
		first := answered.Add(event.GetId())
		answeredMu.Unlock()
		if !first {
			return nil
		}

		answer(telephony.InboundRequest{
			From:                participant.GetAttributes()[livekit.AttrSIPPhoneNumber],
			To:                  participant.GetAttributes()[livekit.AttrSIPTrunkNumber],
			RoomName:            event.GetRoom().GetName(),
			ParticipantIdentity: participant.GetIdentity(),
		})
		return nil
	})
}
