package bridge

import (
	// Internal
	"bridge/internal/events"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

type recorder struct {
	callID  string
	agentID string
	info    telephony.Info
	publish events.Publish
}

// newRecorder makes a recorder that publishes one call's events.
//
// Parameters:
//   - callID: the platform call ID
//   - agentID: the provider's ID for the call's agent
//
// Returns:
//   - the call's recorder
func (b *Bridge) newRecorder(callID, agentID string) *recorder {
	return &recorder{
		callID:  callID,
		agentID: agentID,
		publish: b.publish,
	}
}

// PublishCallStarted publishes CallStarted, before the call is dialed or attached.
//
// Parameters:
//   - direction: whether the call is inbound or outbound
//   - from: the phone number that makes the call
//   - to: the phone number that receives the call
func (r *recorder) PublishCallStarted(direction callsv1.Direction, from, to string) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_CallStarted{CallStarted: &callsv1.CallStarted{Direction: direction, From: from, To: to}},
	})
}

// PublishCallAnswered publishes CallAnswered, before the agent joins.
//
// Parameters:
//   - sipCallID: LiveKit's ID for the SIP call
//   - answeredBy: who answered the call
func (r *recorder) PublishCallAnswered(sipCallID string, answeredBy callsv1.AnsweredBy) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_CallAnswered{CallAnswered: &callsv1.CallAnswered{SipCallId: sipCallID, AnsweredBy: answeredBy}},
	})
}

// PublishParticipantJoined publishes ParticipantJoined, once the participant
// answers or the agent is ready to talk.
//
// Parameters:
//   - kind: whether the participant or the agent joined
func (r *recorder) PublishParticipantJoined(kind callsv1.ParticipantKind) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
			ParticipantId: r.info.ParticipantIdentities[kind],
			Kind:          kind,
		}},
	})
}

// PublishParticipantFailed publishes ParticipantFailed with the error's message, and no code yet.
//
// Parameters:
//   - kind: whether the participant or the agent failed
//   - err: what went wrong
func (r *recorder) PublishParticipantFailed(kind callsv1.ParticipantKind, err error) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_ParticipantFailed{ParticipantFailed: &callsv1.ParticipantFailed{
			ParticipantId: r.info.ParticipantIdentities[kind],
			Kind:          kind,
			Message:       err.Error(),
		}},
	})
}

// PublishParticipantLeft publishes ParticipantLeft, once the participant has
// hung up or the agent's session is over.
//
// Parameters:
//   - kind: whether the participant or the agent left
func (r *recorder) PublishParticipantLeft(kind callsv1.ParticipantKind) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_ParticipantLeft{ParticipantLeft: &callsv1.ParticipantLeft{
			ParticipantId: r.info.ParticipantIdentities[kind],
			Kind:          kind,
		}},
	})
}

// PublishAgentSaid publishes AgentSaid for each turn the agent finishes.
//
// Parameters:
//   - text: what the agent said
func (r *recorder) PublishAgentSaid(text string) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_AgentSaid{AgentSaid: &callsv1.AgentSaid{Text: text}},
	})
}

// PublishAgentHeard publishes AgentHeard for each turn the caller finishes.
//
// Parameters:
//   - text: what the agent heard the caller say
func (r *recorder) PublishAgentHeard(text string) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_AgentHeard{AgentHeard: &callsv1.AgentHeard{Text: text}},
	})
}

// PublishDtmfSent publishes DtmfSent, once the agent's digits are sent.
//
// Parameters:
//   - digits: the digits the agent sent
func (r *recorder) PublishDtmfSent(digits string) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_DtmfSent{DtmfSent: &callsv1.DtmfSent{Digits: digits}},
	})
}

// PublishCallEnded publishes CallEnded.
//
// Parameters:
//   - endedBy: who ended the call
func (r *recorder) PublishCallEnded(endedBy callsv1.EndedBy) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_CallEnded{CallEnded: &callsv1.CallEnded{EndedBy: endedBy}},
	})
}

// PublishCallFailed publishes CallFailed with the error's message, and no code yet.
//
// Parameters:
//   - err: why the call failed
func (r *recorder) PublishCallFailed(err error) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_CallFailed{CallFailed: &callsv1.CallFailed{Message: err.Error()}},
	})
}

// send publishes one of the call's events.
//
// Parameters:
//   - event: the event, without its call ID
func (r *recorder) send(event *callsv1.CallEvent) {
	event.CallId = r.callID
	r.publish(event)
}
