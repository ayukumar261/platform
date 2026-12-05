package bridge

import (
	// Internal
	"bridge/internal/events"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

// Providers
var providers = map[string]callsv1.Provider{
	"cartesia": callsv1.Provider_PROVIDER_CARTESIA,
}

type recorder struct {
	callID   string
	agentID  string
	provider callsv1.Provider
	publish  events.Publish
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
		callID:   callID,
		agentID:  agentID,
		provider: providers[b.agents.Name()],
		publish:  b.publish,
	}
}

// PublishAgentStarted publishes AgentStarted, once the agent is ready to talk.
//
// Parameters:
//   - sessionID: the provider's ID for the agent's session
func (r *recorder) PublishAgentStarted(sessionID string) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_AgentStarted{AgentStarted: &callsv1.AgentStarted{
			Provider:          r.provider,
			ProviderAgentId:   r.agentID,
			ProviderSessionId: sessionID,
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

// PublishAgentInterrupted publishes AgentInterrupted, once the agent's queued audio is cleared.
func (r *recorder) PublishAgentInterrupted() {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_AgentInterrupted{AgentInterrupted: &callsv1.AgentInterrupted{}},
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

// PublishAgentFailed publishes AgentFailed with the error's message, and no code yet.
//
// Parameters:
//   - err: what went wrong
func (r *recorder) PublishAgentFailed(err error) {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_AgentFailed{AgentFailed: &callsv1.AgentFailed{Message: err.Error()}},
	})
}

// PublishAgentEnded publishes AgentEnded, once the agent's session is over.
func (r *recorder) PublishAgentEnded() {
	r.send(&callsv1.CallEvent{
		Event: &callsv1.CallEvent_AgentEnded{AgentEnded: &callsv1.AgentEnded{}},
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
