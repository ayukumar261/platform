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
	testCallID            = "7f89fb58-646e-44f1-b91c-a430c06bc912"
	testNumber            = "+15550000001"
	testParticipantNumber = "+15551234567"
	testRoomName          = "call_" + testParticipantNumber + "_" + testCallID
	testTrunkID           = "ST_test"
	testAgentID           = "agent_123"
)

// Participant Identities
var testIdentities = map[callsv1.ParticipantKind]string{
	callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   "participant-test",
	callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: "agent-test",
}

type fakeCall struct {
	telephony.Call
}

// Info returns who is on the call.
//
// Returns:
//   - the call's details, with testIdentities
func (fakeCall) Info() telephony.Info {
	return telephony.Info{ParticipantIdentities: testIdentities}
}

// Done keeps the participant on the call.
//
// Returns:
//   - a nil channel, which never closes
func (fakeCall) Done() <-chan struct{} { return nil }

// ReadAudio waits until the conversation ends, since the participant is silent.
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

// End pretends to hang up.
//
// Returns:
//   - nil, always
func (fakeCall) End(context.Context) error { return nil }

type fakeService struct {
	attached []telephony.InboundRequest
	dialed   []telephony.OutboundRequest
	err      error
}

// Attach records the inbound call.
//
// Parameters:
//   - request: the call to record
//
// Returns:
//   - a call that stays connected
//   - err, which is nil unless the test sets it
func (s *fakeService) Attach(_ context.Context, request telephony.InboundRequest) (telephony.Call, error) {
	s.attached = append(s.attached, request)
	return fakeCall{}, s.err
}

// Dial records the outbound call.
//
// Parameters:
//   - request: the call to record
//
// Returns:
//   - a call that stays connected
//   - err, which is nil unless the test sets it
func (s *fakeService) Dial(_ context.Context, request telephony.OutboundRequest) (telephony.Call, error) {
	s.dialed = append(s.dialed, request)
	return fakeCall{}, s.err
}

type fakeSession struct {
	agents.Session
	events chan agents.Event
}

// Start pretends to connect to the agent.
//
// Returns:
//   - nil, always
func (s *fakeSession) Start(context.Context) error { return nil }

// Events tells the bridge when the agent ends the session.
//
// Returns:
//   - a channel that is closed once the session is over
func (s *fakeSession) Events() <-chan agents.Event { return s.events }

// Err reports that the session never fails.
//
// Returns:
//   - nil, always
func (s *fakeSession) Err() error { return nil }

// Close pretends to disconnect from the agent.
//
// Returns:
//   - nil, always
func (s *fakeSession) Close(context.Context) error { return nil }

type fakeProvider struct {
	agents.Provider
	session *fakeSession
	config  agents.SessionConfig
	err     error
}

// NewSession records which agent was requested.
//
// Parameters:
//   - config: the agent and audio format to record
//
// Returns:
//   - the test's session
//   - err, which is nil unless the test sets it
func (p *fakeProvider) NewSession(_ context.Context, config agents.SessionConfig) (agents.Session, error) {
	p.config = config
	return p.session, p.err
}

type testBridge struct {
	*Bridge
	service   *fakeService
	provider  *fakeProvider
	published []proto.Message
}

// newTestBridge makes a bridge whose agent ends each call right away.
//
// Returns:
//   - the bridge, which keeps the events it publishes
func newTestBridge() *testBridge {
	session := &fakeSession{events: make(chan agents.Event)}
	close(session.events)

	bridge := &testBridge{service: &fakeService{}, provider: &fakeProvider{session: session}}
	publish := func(event *callsv1.CallEvent) {
		bridge.published = append(bridge.published, event)
	}
	bridge.Bridge = New(bridge.service, bridge.provider, map[string]string{"twilio": testTrunkID}, publish)
	return bridge
}

// newInboundRequest returns a call from testParticipantNumber.
//
// Returns:
//   - a request that can be answered
func newInboundRequest() telephony.InboundRequest {
	return telephony.InboundRequest{
		From:                testParticipantNumber,
		To:                  testNumber,
		RoomName:            testRoomName,
		ParticipantIdentity: testIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP],
	}
}

// newOutboundRequest returns a call to testParticipantNumber.
//
// Returns:
//   - a request that can be dialed
func newOutboundRequest() outbound.Request {
	return outbound.Request{
		RoomName:        testRoomName,
		From:            testNumber,
		To:              testParticipantNumber,
		Carrier:         "twilio",
		Provider:        "cartesia",
		ProviderAgentID: testAgentID,
	}
}

// callStarted returns the event for a call that starts.
//
// Parameters:
//   - direction: whether the call is inbound or outbound
//   - from: the phone number that makes the call
//   - to: the phone number that receives the call
//
// Returns:
//   - the CallStarted event
func callStarted(direction callsv1.Direction, from, to string) *callsv1.CallEvent {
	return &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_CallStarted{
		CallStarted: &callsv1.CallStarted{Direction: direction, From: from, To: to},
	}}
}

// callAnswered returns the event for a call that is answered.
//
// Parameters:
//   - answeredBy: who answered the call
//
// Returns:
//   - the CallAnswered event
func callAnswered(answeredBy callsv1.AnsweredBy) *callsv1.CallEvent {
	return &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_CallAnswered{
		CallAnswered: &callsv1.CallAnswered{By: answeredBy},
	}}
}

// participantJoined returns the event for one side joining the call.
//
// Parameters:
//   - kind: whether the participant or the agent joined
//
// Returns:
//   - the ParticipantJoined event
func participantJoined(kind callsv1.ParticipantKind) *callsv1.CallEvent {
	return &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantJoined{
		ParticipantJoined: &callsv1.ParticipantJoined{ParticipantId: testIdentities[kind], Kind: kind},
	}}
}

// participantLeft returns the event for one side leaving the call.
//
// Parameters:
//   - kind: whether the participant or the agent left
//
// Returns:
//   - the ParticipantLeft event
func participantLeft(kind callsv1.ParticipantKind) *callsv1.CallEvent {
	return &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_ParticipantLeft{
		ParticipantLeft: &callsv1.ParticipantLeft{ParticipantId: testIdentities[kind], Kind: kind},
	}}
}

// callEnded returns the event for a call that ends.
//
// Parameters:
//   - endedBy: who ended the call
//   - reason: why the call ended, or unspecified if it failed
//
// Returns:
//   - the CallEnded event
func callEnded(endedBy callsv1.EndedBy, reason callsv1.EndedReason) *callsv1.CallEvent {
	return &callsv1.CallEvent{CallId: testCallID, Event: &callsv1.CallEvent_CallEnded{
		CallEnded: &callsv1.CallEnded{By: endedBy, Reason: reason},
	}}
}

// expectEvents fails the test unless only the expected events were published,
// in order.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - bridge: holds the events that were published
//   - expected: the events that should have been published
func expectEvents(t *testing.T, bridge *testBridge, expected ...proto.Message) {
	t.Helper()
	if !slices.EqualFunc(bridge.published, expected, proto.Equal) {
		t.Errorf("expected events %v, got %v", expected, bridge.published)
	}
}

func TestAnswerConnectsInboundAgent(t *testing.T) {
	// Start with a participant who called us
	bridge := newTestBridge()
	request := newInboundRequest()

	// Answer the call
	if err := bridge.Answer(t.Context(), request); err != nil {
		t.Fatal(err)
	}

	// Check the right call was joined
	if !slices.Equal(bridge.service.attached, []telephony.InboundRequest{request}) {
		t.Errorf("expected to join %+v, got %+v", request, bridge.service.attached)
	}

	// Check the inbound agent was used
	config := agents.SessionConfig{AgentID: inbound.AgentID, Audio: relay.AudioFormat}
	if bridge.provider.config != config {
		t.Errorf("expected agent %+v, got %+v", config, bridge.provider.config)
	}

	// Check what was published
	expectEvents(t, bridge,
		callStarted(callsv1.Direction_DIRECTION_INBOUND, testParticipantNumber, testNumber),
		callAnswered(callsv1.AnsweredBy_ANSWERED_BY_AGENT),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		callEnded(callsv1.EndedBy_ENDED_BY_AGENT, callsv1.EndedReason_ENDED_REASON_HANG_UP),
	)
}

func TestAnswerEndsCallWhenItCannotJoin(t *testing.T) {
	// Start with a call that cannot be joined
	bridge := newTestBridge()
	bridge.service.err = errors.New("join failed")

	// Answer the call
	if err := bridge.Answer(t.Context(), newInboundRequest()); !errors.Is(err, bridge.service.err) {
		t.Errorf("expected %v, got %v", bridge.service.err, err)
	}

	// Check what was published
	expectEvents(t, bridge,
		callStarted(callsv1.Direction_DIRECTION_INBOUND, testParticipantNumber, testNumber),
		callEnded(callsv1.EndedBy_ENDED_BY_PLATFORM, callsv1.EndedReason_ENDED_REASON_UNSPECIFIED),
	)
}

func TestAnswerEndsCallWhenAgentFails(t *testing.T) {
	// Start with an agent that is unavailable
	bridge := newTestBridge()
	bridge.provider.err = errors.New("agent unavailable")

	// Answer the call
	if err := bridge.Answer(t.Context(), newInboundRequest()); !errors.Is(err, bridge.provider.err) {
		t.Errorf("expected %v, got %v", bridge.provider.err, err)
	}

	// Check what was published
	expectEvents(t, bridge,
		callStarted(callsv1.Direction_DIRECTION_INBOUND, testParticipantNumber, testNumber),
		callAnswered(callsv1.AnsweredBy_ANSWERED_BY_AGENT),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		callEnded(callsv1.EndedBy_ENDED_BY_PLATFORM, callsv1.EndedReason_ENDED_REASON_UNSPECIFIED),
	)
}

func TestAnswerEndsCallWhenCancelled(t *testing.T) {
	// Start with an agent that never ends the call
	bridge := newTestBridge()
	bridge.provider.session.events = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Answer the call
	if err := bridge.Answer(ctx, newInboundRequest()); !errors.Is(err, context.Canceled) {
		t.Errorf("expected %v, got %v", context.Canceled, err)
	}

	// Check what was published
	expectEvents(t, bridge,
		callStarted(callsv1.Direction_DIRECTION_INBOUND, testParticipantNumber, testNumber),
		callAnswered(callsv1.AnsweredBy_ANSWERED_BY_AGENT),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		callEnded(callsv1.EndedBy_ENDED_BY_PLATFORM, callsv1.EndedReason_ENDED_REASON_UNSPECIFIED),
	)
}

func TestDialConnectsRequestedAgent(t *testing.T) {
	// Start with a participant who answers
	bridge := newTestBridge()

	// Dial the participant
	if err := bridge.Dial(t.Context(), newOutboundRequest()); err != nil {
		t.Fatal(err)
	}

	// Check the right number was dialed
	request := telephony.OutboundRequest{TrunkID: testTrunkID, From: testNumber, To: testParticipantNumber, RoomName: testRoomName}
	if !slices.Equal(bridge.service.dialed, []telephony.OutboundRequest{request}) {
		t.Errorf("expected to dial %+v, got %+v", request, bridge.service.dialed)
	}

	// Check the requested agent was used
	config := agents.SessionConfig{AgentID: testAgentID, Audio: relay.AudioFormat}
	if bridge.provider.config != config {
		t.Errorf("expected agent %+v, got %+v", config, bridge.provider.config)
	}

	// Check what was published
	expectEvents(t, bridge,
		callStarted(callsv1.Direction_DIRECTION_OUTBOUND, testNumber, testParticipantNumber),
		callAnswered(callsv1.AnsweredBy_ANSWERED_BY_SIP),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		participantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT),
		participantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP),
		callEnded(callsv1.EndedBy_ENDED_BY_AGENT, callsv1.EndedReason_ENDED_REASON_HANG_UP),
	)
}

func TestDialEndsCallWithReason(t *testing.T) {
	// List the reason for each failed dial
	for _, test := range []struct {
		err    error
		reason callsv1.EndedReason
	}{
		{telephony.ErrBusy, callsv1.EndedReason_ENDED_REASON_BUSY},
		{telephony.ErrNoAnswer, callsv1.EndedReason_ENDED_REASON_NO_ANSWER},
		{telephony.ErrDeclined, callsv1.EndedReason_ENDED_REASON_DECLINED},
		{errors.New("dial failed"), callsv1.EndedReason_ENDED_REASON_UNSPECIFIED},
	} {
		t.Run(test.err.Error(), func(t *testing.T) {
			// Start with a dial that fails
			bridge := newTestBridge()
			bridge.service.err = test.err

			// Dial the participant
			if err := bridge.Dial(t.Context(), newOutboundRequest()); !errors.Is(err, test.err) {
				t.Errorf("expected %v, got %v", test.err, err)
			}

			// Check what was published
			expectEvents(t, bridge,
				callStarted(callsv1.Direction_DIRECTION_OUTBOUND, testNumber, testParticipantNumber),
				callEnded(callsv1.EndedBy_ENDED_BY_PLATFORM, test.reason),
			)
		})
	}
}

func TestDialRejectsUnknownCarrier(t *testing.T) {
	// Start with an unknown carrier
	bridge := newTestBridge()
	request := newOutboundRequest()
	request.Carrier = "unknown"

	// Dial the participant
	if err := bridge.Dial(t.Context(), request); err == nil {
		t.Error("expected an error for an unknown carrier")
	}

	// Check nobody was dialed
	if len(bridge.service.dialed) != 0 {
		t.Errorf("expected no dial, got %+v", bridge.service.dialed)
	}

	// Check what was published
	expectEvents(t, bridge,
		callStarted(callsv1.Direction_DIRECTION_OUTBOUND, testNumber, testParticipantNumber),
		callEnded(callsv1.EndedBy_ENDED_BY_PLATFORM, callsv1.EndedReason_ENDED_REASON_UNSPECIFIED),
	)
}
