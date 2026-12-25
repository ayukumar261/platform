package bridge

import (
	// Standard Library
	"context"
	"errors"
	"slices"
	"testing"

	// Internal
	"bridge/internal/agents"
	"bridge/internal/inbound"
	"bridge/internal/outbound"
	"bridge/internal/relay"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// Constants
const (
	testRoomName      = "call_+15551234567_aB3xYz9QkLmN"
	testSIPCallID     = "SCL_test"
	testParticipantID = "participant-test"
	testAgent         = "agent-42"
)

// Test Call ID
var testCallID = telephony.CallID(testRoomName)

type fakeCalls struct {
	dial   func(context.Context, telephony.OutboundRequest) (telephony.Call, error)
	attach func(context.Context, telephony.InboundRequest) (telephony.Call, error)
}

// Dial passes the request to dial.
//
// Parameters:
//   - ctx: passed to dial
//   - request: passed to dial
//
// Returns:
//   - the call from dial
//   - the error from dial
func (s fakeCalls) Dial(ctx context.Context, request telephony.OutboundRequest) (telephony.Call, error) {
	return s.dial(ctx, request)
}

// Attach passes the request to attach.
//
// Parameters:
//   - ctx: passed to attach
//   - request: passed to attach
//
// Returns:
//   - the call from attach
//   - the error from attach
func (s fakeCalls) Attach(ctx context.Context, request telephony.InboundRequest) (telephony.Call, error) {
	return s.attach(ctx, request)
}

type fakeAgent func(context.Context, agents.SessionConfig) (agents.Session, error)

// Name returns "test".
//
// Returns:
//   - the provider's name
func (fakeAgent) Name() string { return "test" }

// NewSession passes the config to the test function.
//
// Parameters:
//   - ctx: passed to the test function
//   - config: passed to the test function
//
// Returns:
//   - the session from the test function
//   - the error from the test function
func (f fakeAgent) NewSession(ctx context.Context, config agents.SessionConfig) (agents.Session, error) {
	return f(ctx, config)
}

type fakeCall struct {
	telephony.Call
	end func(context.Context) error
}

// Info returns the call's ID and participants.
//
// Returns:
//   - the call's details
func (fakeCall) Info() telephony.Info {
	return telephony.Info{SIPCallID: testSIPCallID, ParticipantIdentities: map[callsv1.ParticipantKind]string{
		callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   testParticipantID,
		callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: testAgent,
	}}
}

// Done keeps the call connected until it is hung up.
//
// Returns:
//   - a nil channel, which never closes
func (fakeCall) Done() <-chan struct{} { return nil }

// ReadAudio waits until the conversation ends, since the caller says nothing.
//
// Parameters:
//   - ctx: ends the wait when it is cancelled
//
// Returns:
//   - nil audio
//   - ctx's error
func (fakeCall) ReadAudio(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// DrainAudio pretends the agent's last words finished playing.
//
// Returns:
//   - nil, always
func (fakeCall) DrainAudio(context.Context) error { return nil }

// End passes the context to end.
//
// Parameters:
//   - ctx: passed to end
//
// Returns:
//   - the error from end
func (c fakeCall) End(ctx context.Context) error {
	return c.end(ctx)
}

// participantLeft returns the event for one side leaving the test call.
//
// Parameters:
//   - participantID: who left
//   - kind: whether the participant or the agent left
//
// Returns:
//   - the ParticipantLeft event
func participantLeft(participantID string, kind callsv1.ParticipantKind) *callsv1.CallEvent {
	return &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantLeft{
		ParticipantLeft: &callsv1.ParticipantLeft{ParticipantId: participantID, Kind: kind},
	}}
}

// ignoreEvents drops a call event.
func ignoreEvents(*callsv1.CallEvent) {}

type fakeSession struct {
	agents.Session
	events chan agents.Event
}

// Start pretends to connect to the agent.
//
// Returns:
//   - nil, always
func (fakeSession) Start(context.Context) error { return nil }

// ID returns the session's ID.
//
// Returns:
//   - "session-test", always
func (fakeSession) ID() string { return "session-test" }

// Events delivers the queued agent events.
//
// Returns:
//   - the channel of queued events, or nil if none were queued
func (s fakeSession) Events() <-chan agents.Event { return s.events }

// Err reports that the session never fails.
//
// Returns:
//   - nil, always
func (fakeSession) Err() error { return nil }

// Close pretends to disconnect from the agent.
//
// Returns:
//   - nil, always
func (fakeSession) Close(context.Context) error { return nil }

// answerWithSession answers a call whose agent session never fails.
//
// Parameters:
//   - ctx: the context that Answer runs with
//   - agentHangsUp: whether the agent ends its session as soon as it starts
//
// Returns:
//   - the events that Answer publishes
func answerWithSession(ctx context.Context, agentHangsUp bool) []*callsv1.CallEvent {
	session := fakeSession{}
	if agentHangsUp {
		session.events = make(chan agents.Event)
		close(session.events)
	}
	calls := fakeCalls{
		attach: func(context.Context, telephony.InboundRequest) (telephony.Call, error) {
			return fakeCall{end: func(context.Context) error { return nil }}, nil
		},
	}
	provider := fakeAgent(func(context.Context, agents.SessionConfig) (agents.Session, error) {
		return session, nil
	})

	var published []*callsv1.CallEvent
	bridge := New(calls, provider, nil, func(event *callsv1.CallEvent) {
		published = append(published, event)
	})
	bridge.Answer(ctx, telephony.InboundRequest{RoomName: testRoomName})
	return published
}

// expectEvents fails the test unless published matches expected.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - published: the events that were published
//   - expected: the events that should have been published, in order
func expectEvents(t *testing.T, published, expected []*callsv1.CallEvent) {
	t.Helper()
	equal := slices.EqualFunc(published, expected, func(a, b *callsv1.CallEvent) bool {
		return proto.Equal(a, b)
	})
	if !equal {
		t.Fatalf("expected %v, got %v", expected, published)
	}
}

func TestDialUsesTheRequestedCarrierNumberAndRoom(t *testing.T) {
	failed := errors.New("dial failed")
	dials := 0
	calls := fakeCalls{
		dial: func(_ context.Context, request telephony.OutboundRequest) (telephony.Call, error) {
			dials++
			expected := telephony.OutboundRequest{TrunkID: "ST_twilio", From: "+15550000000", To: "+15551234567", RoomName: testRoomName}
			if request != expected {
				t.Fatalf("unexpected outbound request: %+v", request)
			}
			return nil, failed
		},
	}
	bridge := New(calls, fakeAgent(nil), map[string]string{"twilio": "ST_twilio"}, ignoreEvents)
	request := outbound.Request{RoomName: testRoomName, From: "+15550000000", To: "+15551234567", Carrier: "twilio", Provider: "test", ProviderAgentID: "outbound-agent"}
	if err := bridge.Dial(t.Context(), request); !errors.Is(err, failed) {
		t.Fatalf("expected the dial failure, got %v", err)
	}
	if dials != 1 {
		t.Fatalf("expected one dial, got %d", dials)
	}
}

func TestDialRejectsUnknownCarrierBeforeDialing(t *testing.T) {
	calls := fakeCalls{
		dial: func(context.Context, telephony.OutboundRequest) (telephony.Call, error) {
			t.Fatal("an unknown carrier must not start a call")
			return nil, nil
		},
	}
	bridge := New(calls, fakeAgent(nil), map[string]string{"twilio": "ST_twilio"}, ignoreEvents)
	if err := bridge.Dial(t.Context(), outbound.Request{Carrier: "unknown", Provider: "test"}); err == nil {
		t.Fatal("expected an error for an unknown carrier")
	}
}

func TestCallsUseMatchingAgentAndHangUpIfAgentSetupFails(t *testing.T) {
	for _, direction := range []string{"inbound", "outbound"} {
		t.Run(direction, func(t *testing.T) {
			failed := errors.New("agent setup failed")
			ended := false
			call := fakeCall{end: func(context.Context) error {
				ended = true
				return nil
			}}
			incoming := telephony.InboundRequest{RoomName: testRoomName, ParticipantIdentity: "caller"}
			requests := 0
			calls := fakeCalls{
				attach: func(_ context.Context, request telephony.InboundRequest) (telephony.Call, error) {
					requests++
					if direction != "inbound" || request != incoming {
						t.Fatalf("unexpected inbound request: %+v", request)
					}
					return call, nil
				},
				dial: func(context.Context, telephony.OutboundRequest) (telephony.Call, error) {
					requests++
					if direction != "outbound" {
						t.Fatal("an inbound call must not dial out")
					}
					return call, nil
				},
			}

			// Check the selected agent as the bridge requests its session
			provider := fakeAgent(func(_ context.Context, config agents.SessionConfig) (agents.Session, error) {
				agentID := inbound.AgentID
				if direction == "outbound" {
					agentID = "outbound-agent"
				}
				if config.AgentID != agentID || config.Audio != relay.AudioFormat {
					t.Fatalf("unexpected agent configuration: %+v", config)
				}
				return nil, failed
			})
			bridge := New(calls, provider, map[string]string{"twilio": "ST_twilio"}, ignoreEvents)
			var err error
			if direction == "inbound" {
				err = bridge.Answer(t.Context(), incoming)
			} else {
				err = bridge.Dial(t.Context(), outbound.Request{RoomName: testRoomName, From: "+15550000000", To: "+15551234567", Carrier: "twilio", Provider: "test", ProviderAgentID: "outbound-agent"})
			}
			if !errors.Is(err, failed) || !ended {
				t.Fatalf("expected an agent failure and hangup, got %v, ended=%v", err, ended)
			}
			if requests != 1 {
				t.Fatalf("expected one call request, got %d", requests)
			}
		})
	}
}

func TestDialPublishesFailedDial(t *testing.T) {
	calls := fakeCalls{
		dial: func(context.Context, telephony.OutboundRequest) (telephony.Call, error) {
			return nil, errors.New("busy")
		},
	}
	var published []*callsv1.CallEvent
	bridge := New(calls, fakeAgent(nil), map[string]string{"twilio": "ST_twilio"}, func(event *callsv1.CallEvent) {
		published = append(published, event)
	})

	request := outbound.Request{RoomName: testRoomName, From: "+15550000000", To: "+15551234567", Carrier: "twilio", Provider: "test", ProviderAgentID: "agent-test"}
	bridge.Dial(t.Context(), request)

	expectEvents(t, published, []*callsv1.CallEvent{
		{CallId: testCallID, Event: &callsv1.CallEvent_CallStarted{CallStarted: &callsv1.CallStarted{
			Direction: callsv1.Direction_DIRECTION_OUTBOUND,
			From:      "+15550000000",
			To:        "+15551234567",
		}}},
		{CallId: testCallID, Event: &callsv1.CallEvent_CallFailed{CallFailed: &callsv1.CallFailed{
			Message: "dial outbound call: busy",
		}}},
	})
}

func TestDialPublishesParticipantAnswering(t *testing.T) {
	calls := fakeCalls{
		dial: func(context.Context, telephony.OutboundRequest) (telephony.Call, error) {
			return fakeCall{end: func(context.Context) error { return nil }}, nil
		},
	}
	provider := fakeAgent(func(context.Context, agents.SessionConfig) (agents.Session, error) {
		return nil, errors.New("agent unavailable")
	})
	var published []*callsv1.CallEvent
	bridge := New(calls, provider, map[string]string{"twilio": "ST_twilio"}, func(event *callsv1.CallEvent) {
		published = append(published, event)
	})

	bridge.Dial(t.Context(), outbound.Request{RoomName: testRoomName, Carrier: "twilio"})

	expectEvents(t, published[1:2], []*callsv1.CallEvent{
		{CallId: testCallID, Event: &callsv1.CallEvent_CallAnswered{CallAnswered: &callsv1.CallAnswered{
			SipCallId:  testSIPCallID,
			AnsweredBy: callsv1.AnsweredBy_ANSWERED_BY_SIP,
		}}},
	})
}

func TestAnswerPublishesFailedAgentSetup(t *testing.T) {
	calls := fakeCalls{
		attach: func(context.Context, telephony.InboundRequest) (telephony.Call, error) {
			return fakeCall{end: func(context.Context) error { return nil }}, nil
		},
	}
	provider := fakeAgent(func(context.Context, agents.SessionConfig) (agents.Session, error) {
		return nil, errors.New("agent unavailable")
	})
	var published []*callsv1.CallEvent
	bridge := New(calls, provider, nil, func(event *callsv1.CallEvent) {
		published = append(published, event)
	})

	request := telephony.InboundRequest{RoomName: testRoomName, From: "+15551234567", To: "+16692011081"}
	bridge.Answer(t.Context(), request)

	expectEvents(t, published, []*callsv1.CallEvent{
		{CallId: testCallID, Event: &callsv1.CallEvent_CallStarted{CallStarted: &callsv1.CallStarted{
			Direction: callsv1.Direction_DIRECTION_INBOUND,
			From:      "+15551234567",
			To:        "+16692011081",
		}}},
		{CallId: testCallID, Event: &callsv1.CallEvent_CallAnswered{CallAnswered: &callsv1.CallAnswered{
			SipCallId:  testSIPCallID,
			AnsweredBy: callsv1.AnsweredBy_ANSWERED_BY_AGENT,
		}}},
		{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
			ParticipantId: testParticipantID,
			Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_SIP,
		}}},
		{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantFailed{ParticipantFailed: &callsv1.ParticipantFailed{
			ParticipantId: testAgent,
			Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT,
			Message:       "agent unavailable",
		}}},
		participantLeft(testParticipantID, callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		{CallId: testCallID, Event: &callsv1.CallEvent_CallFailed{CallFailed: &callsv1.CallFailed{
			Message: "create agent session: agent unavailable",
		}}},
	})
}

func TestAnswerPublishesAgentHangingUp(t *testing.T) {
	published := answerWithSession(t.Context(), true)

	expectEvents(t, published[3:], []*callsv1.CallEvent{
		{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
			ParticipantId: testAgent,
			Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT,
		}}},
		participantLeft(testAgent, callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(testParticipantID, callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		{CallId: testCallID, Event: &callsv1.CallEvent_CallEnded{CallEnded: &callsv1.CallEnded{EndedBy: callsv1.EndedBy_ENDED_BY_AGENT}}},
	})
}

func TestAnswerPublishesShutdownAsPlatformHangingUp(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	published := answerWithSession(ctx, false)

	last := published[len(published)-1]
	if endedBy := last.GetCallEnded().GetEndedBy(); endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM {
		t.Fatalf("expected the platform to end the call, got %v", last)
	}
}
