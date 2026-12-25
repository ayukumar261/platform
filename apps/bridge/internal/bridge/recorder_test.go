package bridge

import (
	// Standard Library
	"errors"
	"testing"

	// Internal
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// testRecorder returns a recorder for testCallID that keeps what it publishes.
//
// Returns:
//   - the recorder
//   - the events it publishes, in order
func testRecorder() (*recorder, *[]*callsv1.CallEvent) {
	published := &[]*callsv1.CallEvent{}
	publish := func(event *callsv1.CallEvent) {
		*published = append(*published, event)
	}
	return &recorder{
		callID:  testCallID,
		agentID: "agent-test",
		info: telephony.Info{ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   testParticipantID,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: testAgent,
		}},
		publish: publish,
	}, published
}

func TestRecorderPublishesEachEvent(t *testing.T) {
	for _, test := range []struct {
		name     string
		publish  func(r *recorder)
		expected *callsv1.CallEvent
	}{
		{
			name:    "participant joins",
			publish: func(r *recorder) { r.PublishParticipantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP) },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
				ParticipantId: testParticipantID,
				Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_SIP,
			}}},
		},
		{
			name: "agent joins",
			publish: func(r *recorder) {
				r.PublishParticipantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
			},
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
				ParticipantId: testAgent,
				Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT,
			}}},
		},
		{
			name: "agent fails",
			publish: func(r *recorder) {
				r.PublishParticipantFailed(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT, errors.New("agent unavailable"))
			},
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantFailed{ParticipantFailed: &callsv1.ParticipantFailed{
				ParticipantId: testAgent,
				Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT,
				Message:       "agent unavailable",
			}}},
		},
		{
			name:     "agent sends digits",
			publish:  func(r *recorder) { r.PublishDtmfSent("1#") },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_DtmfSent{DtmfSent: &callsv1.DtmfSent{Digits: "1#"}}},
		},
		{
			name:     "agent leaves",
			publish:  func(r *recorder) { r.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT) },
			expected: participantLeft(testAgent, callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		},
		{
			name:     "participant leaves",
			publish:  func(r *recorder) { r.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP) },
			expected: participantLeft(testParticipantID, callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		},
		{
			name:     "agent speaks",
			publish:  func(r *recorder) { r.PublishAgentSaid("Hello") },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentSaid{AgentSaid: &callsv1.AgentSaid{Text: "Hello"}}},
		},
		{
			name:     "caller speaks",
			publish:  func(r *recorder) { r.PublishAgentHeard("Hi") },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentHeard{AgentHeard: &callsv1.AgentHeard{Text: "Hi"}}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder, published := testRecorder()
			test.publish(recorder)
			if len(*published) != 1 || !proto.Equal((*published)[0], test.expected) {
				t.Errorf("expected %v, got %v", test.expected, *published)
			}
		})
	}
}
