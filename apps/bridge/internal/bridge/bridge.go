package bridge

import (
	// Standard Library
	"context"
	"fmt"
	"time"

	// Internal
	"bridge/internal/agents"
	"bridge/internal/events"
	"bridge/internal/outbound"
	"bridge/internal/relay"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

// Constants
// TODO: Delete when inbound calls choose their own agent
const inboundAgentID = "agent_41pN1ypfNG7t3egkf9rLKq"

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
	recorder := b.newRecorder(telephony.CallID(request.RoomName), inboundAgentID)
	recorder.PublishCallStarted(callsv1.Direction_DIRECTION_INBOUND, request.From, request.To)

	// Join the call, giving up if it takes too long
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	call, err := b.calls.AttachInbound(setup, request)
	cancel()
	if err != nil {
		err = fmt.Errorf("attach inbound call: %w", err)
		recorder.PublishCallFailed(err)
		return err
	}

	return b.talk(ctx, call, recorder)
}

// Dial calls a number through a carrier, connects the requested agent, and
// returns when the call ends. It publishes the call's events along the way.
//
// Parameters:
//   - ctx: hangs up early if it is cancelled
//   - carrier: the carrier to call through, such as "telnyx"
//   - request: the accepted room, destination number, and agent
//
// Returns:
//   - nil when the call ends normally
//   - an error if the carrier or provider is unknown, or the call fails
func (b *Bridge) Dial(ctx context.Context, carrier string, request outbound.Request) error {
	recorder := b.newRecorder(telephony.CallID(request.RoomName), request.ProviderAgentID)
	recorder.PublishCallStarted(callsv1.Direction_DIRECTION_OUTBOUND, outbound.PhoneNumber, request.To)

	trunkID, ok := b.trunkIDs[carrier]
	if !ok {
		err := fmt.Errorf("unknown carrier %q", carrier)
		recorder.PublishCallFailed(err)
		return err
	}
	if request.Provider != b.agents.Name() {
		err := fmt.Errorf("unknown provider %q", request.Provider)
		recorder.PublishCallFailed(err)
		return err
	}

	// Call the number from a new room, giving up if nobody answers in time
	setup, cancel := context.WithTimeout(ctx, time.Minute)
	call, err := b.calls.DialOutbound(setup, telephony.OutboundRequest{
		TrunkID:  trunkID,
		To:       request.To,
		RoomName: request.RoomName,
	})
	cancel()
	if err != nil {
		err = fmt.Errorf("dial outbound call: %w", err)
		recorder.PublishCallFailed(err)
		return err
	}

	return b.talk(ctx, call, recorder)
}

// talk lets the call's agent talk, returns when the call ends, and publishes
// how the call ended. relay.Connect publishes what happens to the agent. A
// call that fails while the bridge stops counts as ended by the platform.
//
// Parameters:
//   - ctx: hangs up early if it is cancelled
//   - call: the answered phone call
//   - recorder: publishes the call's events, and knows its agent
//
// Returns:
//   - nil when the call ends normally
//   - an error if the agent or the call fails
func (b *Bridge) talk(ctx context.Context, call telephony.Call, recorder *recorder) error {
	recorder.PublishCallAnswered(call.Info().ID)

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
