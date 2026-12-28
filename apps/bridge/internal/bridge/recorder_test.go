package bridge

import (
	// Standard Library
	"testing"

	// Internal
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

func TestRecorderPublishesConversation(t *testing.T) {
	// Start with a recorder for one call
	bridge := newTestBridge()
	recorder := bridge.newRecorder(testCallID, testAgentID)
	recorder.info = telephony.Info{ParticipantIdentities: testIdentities}

	// Publish what the agent does
	recorder.PublishParticipantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
	recorder.PublishAgentSaid("Hello")
	recorder.PublishAgentHeard("Hi")
	recorder.PublishDtmfSent("1#")
	recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)

	// Check what was published
	expectEvents(t, bridge,
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		&callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentSaid{AgentSaid: &callsv1.AgentSaid{Text: "Hello"}}},
		&callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentHeard{AgentHeard: &callsv1.AgentHeard{Text: "Hi"}}},
		&callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_DtmfSent{DtmfSent: &callsv1.DtmfSent{Digits: "1#"}}},
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
	)
}
