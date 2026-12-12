package inbound

import (
	// Standard Library
	"net/http"
	"strings"
	"sync"
	"time"

	// Internal
	"bridge/internal/events"
	"bridge/internal/httperror"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"

	// LiveKit
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/utils"
	"github.com/livekit/protocol/webhook"

	// Protobuf
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Constants
const recentWebhooks = 1024

// Webhook Event Namespace
var webhookEventNamespace = uuid.MustParse("8cb5ad37-ed01-4107-a909-2640d43b0d32")

// Webhook handles LiveKit's webhooks. It publishes each phone or agent that
// joins or leaves a call's room, and calls answer for each phone call that the
// dispatch rule places in a room.
//
// answer must return quickly, because LiveKit waits for the response. LiveKit
// delivers a webhook again if a delivery fails, so a call is answered only
// once. httperror.Handler sends and logs every rejection, with the reason that
// the signature check failed.
//
// Parameters:
//   - keys: the LiveKit API keys that sign the webhooks
//   - answer: starts answering one call in the background
//   - publish: queues each participant event
//
// Returns:
//   - a handler that rejects other methods and webhooks without a valid signature
func Webhook(keys auth.KeyProvider, answer func(telephony.InboundRequest), publish events.Publish) http.Handler {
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

		// Publish a phone or agent joining or leaving a call's room
		callEvent := participantEvent(event)
		if callEvent == nil {
			return nil
		}
		publish(callEvent)

		// Answer a phone that the dispatch rule placed in the room
		participant := event.GetParticipant()
		if callEvent.GetParticipantJoined().GetKind() != callsv1.ParticipantKind_PARTICIPANT_KIND_SIP ||
			participant.GetAttributes()[livekit.AttrSIPDispatchRuleID] == "" {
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

// participantEvent turns a phone or agent joining or leaving a call's room
// into a call event, with a stable UUID and LiveKit's event time.
//
// Parameters:
//   - event: the verified webhook
//
// Returns:
//   - the call event, or nil if the webhook is about something else
func participantEvent(event *livekit.WebhookEvent) *callsv1.CallEvent {
	callID := telephony.CallID(event.GetRoom().GetName())
	if callID == "" {
		return nil
	}

	// Tell phones from the bridge's agents
	participant := event.GetParticipant()
	var kind callsv1.ParticipantKind
	switch {
	case participant.GetKind() == livekit.ParticipantInfo_SIP:
		kind = callsv1.ParticipantKind_PARTICIPANT_KIND_SIP
	case participant.GetKind() == livekit.ParticipantInfo_STANDARD && strings.HasPrefix(participant.GetIdentity(), telephony.AgentIdentityPrefix):
		kind = callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT
	default:
		return nil
	}

	callEvent := &callsv1.CallEvent{
		Id:         participantEventID(event),
		CallId:     callID,
		OccurredAt: timestamppb.New(time.Unix(event.GetCreatedAt(), 0)),
	}
	switch event.GetEvent() {
	case webhook.EventParticipantJoined:
		callEvent.Event = &callsv1.CallEvent_ParticipantJoined{
			ParticipantJoined: &callsv1.ParticipantJoined{ParticipantId: participant.GetIdentity(), Kind: kind},
		}
	case webhook.EventParticipantLeft:
		callEvent.Event = &callsv1.CallEvent_ParticipantLeft{
			ParticipantLeft: &callsv1.ParticipantLeft{ParticipantId: participant.GetIdentity()},
		}
	default:
		return nil
	}
	return callEvent
}

// participantEventID makes the same UUID for every delivery of one LiveKit event.
//
// Parameters:
//   - event: the verified webhook with LiveKit's delivery ID and event kind
//
// Returns:
//   - a version 5 UUID derived from the delivery ID and event kind
func participantEventID(event *livekit.WebhookEvent) string {
	return uuid.NewSHA1(webhookEventNamespace, []byte(event.GetEvent()+"\x00"+event.GetId())).String()
}
