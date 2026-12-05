package bridge

import (
	// Standard Library
	"errors"
	"testing"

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
		callID:   testCallID,
		agentID:  "agent-test",
		provider: callsv1.Provider_PROVIDER_CARTESIA,
		publish:  publish,
	}, published
}

func TestRecorderPublishesEachEvent(t *testing.T) {
	for _, test := range []struct {
		name     string
		publish  func(r *recorder)
		expected *callsv1.CallEvent
	}{
		{
			name:    "agent starts",
			publish: func(r *recorder) { r.PublishAgentStarted("session-test") },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentStarted{AgentStarted: &callsv1.AgentStarted{
				Provider:          callsv1.Provider_PROVIDER_CARTESIA,
				ProviderAgentId:   "agent-test",
				ProviderSessionId: "session-test",
			}}},
		},
		{
			name:     "agent fails",
			publish:  func(r *recorder) { r.PublishAgentFailed(errors.New("agent unavailable")) },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentFailed{AgentFailed: &callsv1.AgentFailed{Message: "agent unavailable"}}},
		},
		{
			name:     "caller interrupts",
			publish:  func(r *recorder) { r.PublishAgentInterrupted() },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentInterrupted{AgentInterrupted: &callsv1.AgentInterrupted{}}},
		},
		{
			name:     "agent sends digits",
			publish:  func(r *recorder) { r.PublishDtmfSent("1#") },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_DtmfSent{DtmfSent: &callsv1.DtmfSent{Digits: "1#"}}},
		},
		{
			name:     "agent ends",
			publish:  func(r *recorder) { r.PublishAgentEnded() },
			expected: &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_AgentEnded{AgentEnded: &callsv1.AgentEnded{}}},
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
