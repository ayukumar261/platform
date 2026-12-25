package bridge

import (
	// Standard Library
	"context"
	"fmt"
	"time"

	// Internal
	"bridge/internal/agents"
	"bridge/internal/events"
	"bridge/internal/inbound"
	"bridge/internal/outbound"
	"bridge/internal/relay"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

type Bridge struct {
	calls    telephony.Service
	agents   agents.Provider
	trunkIDs map[string]string
	publish  events.Publish
}

// New prepares the bridge for inbound and outbound calls without starting a call.
//
// Parameters:
//   - calls: attaches incoming calls and dials outgoing calls
//   - provider: creates the agent session for each call
//   - trunkIDs: each carrier's outbound trunk ID, prepared during startup
//   - publish: queues each call's events
//
// Returns:
//   - a bridge ready to answer and dial calls
func New(calls telephony.Service, provider agents.Provider, trunkIDs map[string]string, publish events.Publish) *Bridge {
	return &Bridge{
		calls:    calls,
		agents:   provider,
		trunkIDs: trunkIDs,
		publish:  publish,
	}
}

// Answer connects the inbound agent to a call, and returns when the call ends.
// It publishes the call's events along the way.
//
// Parameters:
//   - ctx: hangs up early if it is cancelled
//   - request: the room and the phone participant that LiveKit reported
//
// Returns:
//   - nil when the call ends normally
//   - an error if the call cannot be answered or fails
func (b *Bridge) Answer(ctx context.Context, request telephony.InboundRequest) error {
	recorder := b.newRecorder(telephony.CallID(request.RoomName), inbound.AgentID)
	recorder.PublishCallStarted(callsv1.Direction_DIRECTION_INBOUND, request.From, request.To)

	// Join the call, giving up if it takes too long
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	call, err := b.calls.Attach(setup, request)
	cancel()
	if err != nil {
		err = fmt.Errorf("attach inbound call: %w", err)
		recorder.PublishCallFailed(err)
		return err
	}

	return b.talk(ctx, call, callsv1.AnsweredBy_ANSWERED_BY_AGENT, recorder)
}

// Dial calls a number through the requested carrier, connects the requested
// agent, and returns when the call ends. It publishes the call's events along the way.
//
// Parameters:
//   - ctx: hangs up early if it is cancelled
//   - request: the accepted room, numbers, carrier, and agent
//
// Returns:
//   - nil when the call ends normally
//   - an error if the carrier is unknown, or the call fails
func (b *Bridge) Dial(ctx context.Context, request outbound.Request) error {
	recorder := b.newRecorder(telephony.CallID(request.RoomName), request.ProviderAgentID)
	recorder.PublishCallStarted(callsv1.Direction_DIRECTION_OUTBOUND, request.From, request.To)

	trunkID, ok := b.trunkIDs[request.Carrier]
	if !ok {
		err := fmt.Errorf("unknown carrier %q", request.Carrier)
		recorder.PublishCallFailed(err)
		return err
	}

	// Call the number from a new room, giving up if nobody answers in time
	setup, cancel := context.WithTimeout(ctx, time.Minute)
	call, err := b.calls.Dial(setup, telephony.OutboundRequest{
		TrunkID:  trunkID,
		From:     request.From,
		To:       request.To,
		RoomName: request.RoomName,
	})
	cancel()
	if err != nil {
		err = fmt.Errorf("dial outbound call: %w", err)
		recorder.PublishCallFailed(err)
		return err
	}

	return b.talk(ctx, call, callsv1.AnsweredBy_ANSWERED_BY_SIP, recorder)
}

// talk lets the call's agent talk, returns when the call ends, and publishes
// how the call ended. relay.Connect publishes what happens in between. A
// call that fails while the bridge stops counts as ended by the platform.
//
// Parameters:
//   - ctx: hangs up early if it is cancelled
//   - call: the answered phone call
//   - answeredBy: who answered the call
//   - recorder: publishes the call's events, and knows its agent
//
// Returns:
//   - nil when the call ends normally
//   - an error if the agent or the call fails
func (b *Bridge) talk(ctx context.Context, call telephony.Call, answeredBy callsv1.AnsweredBy, recorder *recorder) error {
	recorder.info = call.Info()
	recorder.PublishCallAnswered(recorder.info.SIPCallID, answeredBy)
	recorder.PublishParticipantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP)

	endedBy, err := relay.Connect(ctx, call, b.agents, recorder.agentID, recorder)
	switch {
	case err == nil:
		recorder.PublishCallEnded(endedBy)
	case ctx.Err() != nil:
		recorder.PublishCallEnded(callsv1.EndedBy_ENDED_BY_PLATFORM)
	case err != nil:
		recorder.PublishCallFailed(err)
	}
	return err
}
