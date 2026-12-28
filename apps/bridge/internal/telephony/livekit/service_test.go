package livekit

import (
	// Standard Library
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	// Internal
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/utils/xtwirp"

	// Protobuf
	"google.golang.org/protobuf/proto"

	// Twirp
	"github.com/twitchtv/twirp"
)

// Constants
const (
	testAPIKey            = "test-api-key"
	testAPISecret         = "test-api-secret"
	testTrunkID           = "ST_test"
	testSIPCallID         = "SCL_test"
	testRoomName          = "call_test"
	testNumber            = "+15550000001"
	testParticipantID     = "participant-test"
	testParticipantNumber = "+15551234567"
)

type fakeLiveKit struct {
	livekit.SIP
	livekit.RoomService
	participant *livekit.ParticipantInfo
	dialErr     error
	lookupErr   error
	removeErr   error
	dialed      []*livekit.CreateSIPParticipantRequest
	removed     []*livekit.RoomParticipantIdentity
}

// CreateSIPParticipant records the dial, and answers it.
//
// Parameters:
//   - request: the dial to record
//
// Returns:
//   - the participant who answered, with testSIPCallID
//   - dialErr, which is nil unless the test sets it
func (f *fakeLiveKit) CreateSIPParticipant(_ context.Context, request *livekit.CreateSIPParticipantRequest) (*livekit.SIPParticipantInfo, error) {
	f.dialed = append(f.dialed, request)
	return &livekit.SIPParticipantInfo{SipCallId: testSIPCallID}, f.dialErr
}

// GetParticipant looks up the participant in the room.
//
// Returns:
//   - the participant that the test sets
//   - lookupErr, which is nil unless the test sets it
func (f *fakeLiveKit) GetParticipant(context.Context, *livekit.RoomParticipantIdentity) (*livekit.ParticipantInfo, error) {
	return f.participant, f.lookupErr
}

// RemoveParticipant records the removal, which hangs up the call.
//
// Parameters:
//   - request: the removal to record
//
// Returns:
//   - an empty response
//   - removeErr, which is nil unless the test sets it
func (f *fakeLiveKit) RemoveParticipant(_ context.Context, request *livekit.RoomParticipantIdentity) (*livekit.RemoveParticipantResponse, error) {
	f.removed = append(f.removed, request)
	return &livekit.RemoveParticipantResponse{}, f.removeErr
}

type fakeRoom struct {
	transport
	joinErr    error
	readyErr   error
	joined     bool
	identities map[callsv1.ParticipantKind]string
	codes      []uint32
	digits     []string
}

// join records that the agent joined the room.
//
// Parameters:
//   - identities: the agent and the participant in the call
//
// Returns:
//   - the room, or nil if joinErr is set
//   - joinErr, which is nil unless the test sets it
func (r *fakeRoom) join(_ context.Context, _ string, identities map[callsv1.ParticipantKind]string) (transport, error) {
	// Fail to join if the test asks
	if r.joinErr != nil {
		return nil, r.joinErr
	}
	r.joined = true
	r.identities = identities
	return r, nil
}

// WaitReady pretends the participant can hear the agent.
//
// Returns:
//   - readyErr, which is nil unless the test sets it
func (r *fakeRoom) WaitReady(context.Context) error { return r.readyErr }

// SendDigit records the digit.
//
// Parameters:
//   - code: the digit's DTMF code to record
//   - digit: the digit's character to record
//
// Returns:
//   - nil, always
func (r *fakeRoom) SendDigit(code uint32, digit string) error {
	r.codes = append(r.codes, code)
	r.digits = append(r.digits, digit)
	return nil
}

// Close records that the agent left the room.
func (r *fakeRoom) Close() { r.joined = false }

// newParticipant returns the participant that LiveKit creates for a phone call.
//
// Returns:
//   - a SIP participant with testSIPCallID
func newParticipant() *livekit.ParticipantInfo {
	return &livekit.ParticipantInfo{
		Identity:   testParticipantID,
		Kind:       livekit.ParticipantInfo_SIP,
		Attributes: map[string]string{livekit.AttrSIPCallID: testSIPCallID},
	}
}

// newTestService returns a service that uses fake for requests and room for
// every room it joins.
//
// Parameters:
//   - t: closes the server when the test ends
//   - fake: answers the SIP and room requests
//   - room: stands in for the room and its audio
//
// Returns:
//   - a service that never contacts LiveKit
func newTestService(t *testing.T, fake *fakeLiveKit, room *fakeRoom) *Service {
	t.Helper()

	// Send all requests to the fake
	sip := livekit.NewSIPServer(fake)
	rooms := livekit.NewRoomServiceServer(fake)
	mux := http.NewServeMux()
	mux.Handle(sip.PathPrefix(), sip)
	mux.Handle(rooms.PathPrefix(), rooms)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	service := New(server.URL, testAPIKey, testAPISecret, nil)
	service.join = room.join
	return service
}

// dial calls testParticipantNumber.
//
// Parameters:
//   - ctx: the context that Dial runs with
//   - service: the service that places the call
//
// Returns:
//   - the answered call
//   - the error from Dial
func dial(ctx context.Context, service *Service) (telephony.Call, error) {
	return service.Dial(ctx, telephony.OutboundRequest{
		TrunkID:  testTrunkID,
		From:     testNumber,
		To:       testParticipantNumber,
		RoomName: testRoomName,
	})
}

// attach joins a call from testParticipantNumber.
//
// Parameters:
//   - ctx: the context that Attach runs with
//   - service: the service that joins the call
//
// Returns:
//   - the joined call
//   - the error from Attach
func attach(ctx context.Context, service *Service) (telephony.Call, error) {
	return service.Attach(ctx, telephony.InboundRequest{
		From:                testParticipantNumber,
		To:                  testNumber,
		RoomName:            testRoomName,
		ParticipantIdentity: testParticipantID,
	})
}

// expectHangUp fails the test unless the participant was removed once, and the
// agent is not in the room.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - fake: holds the removals that LiveKit received
//   - room: knows whether the agent is still there
//   - participantID: the participant who should have been removed
func expectHangUp(t *testing.T, fake *fakeLiveKit, room *fakeRoom, participantID string) {
	t.Helper()

	// Check only the participant was removed
	expected := &livekit.RoomParticipantIdentity{Room: testRoomName, Identity: participantID}
	if len(fake.removed) != 1 || !proto.Equal(fake.removed[0], expected) {
		t.Errorf("expected to remove only %v, got %v", expected, fake.removed)
	}

	// Check the agent is not in the room
	if room.joined {
		t.Error("expected the agent to leave the room")
	}
}

func TestDialPlacesCall(t *testing.T) {
	// Start with a participant who answers
	fake := &fakeLiveKit{}

	// Dial the participant
	call, err := dial(t.Context(), newTestService(t, fake, &fakeRoom{}))
	if err != nil {
		t.Fatal(err)
	}

	// Check LiveKit dialed once
	if len(fake.dialed) != 1 {
		t.Fatalf("expected one dial, got %v", fake.dialed)
	}
	request := fake.dialed[0]

	// Check the trunk and phone numbers
	if request.SipTrunkId != testTrunkID || request.SipNumber != testNumber || request.SipCallTo != testParticipantNumber {
		t.Errorf("unexpected trunk or numbers: %v", request)
	}

	// Check the room and participant
	info := call.Info()
	if request.RoomName != testRoomName || request.ParticipantIdentity != info.ParticipantIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP] {
		t.Errorf("unexpected room or identity: %v", request)
	}

	// Check LiveKit waits for an answer
	if !request.WaitUntilAnswered {
		t.Error("expected to wait until the call is answered")
	}

	// Check the call's details
	if info.SIPCallID != testSIPCallID || info.Direction != telephony.Outbound {
		t.Errorf("unexpected call info: %+v", info)
	}
}

func TestDialHangsUpWhenNobodyAnswers(t *testing.T) {
	// Start with a participant who does not answer
	fake := &fakeLiveKit{dialErr: twirp.NewError(twirp.Unavailable, "test error")}
	room := &fakeRoom{}

	// Dial the participant
	if _, err := dial(t.Context(), newTestService(t, fake, room)); err == nil {
		t.Fatal("expected a dial error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, room.identities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP])
}

func TestDialReportsWhyNobodyTalked(t *testing.T) {
	// List what LiveKit says for each reason
	for name, test := range map[string]struct {
		dialErr  error
		expected error
	}{
		"busy here":       {xtwirp.ToError(&livekit.SIPStatus{Code: livekit.SIPStatusCode_SIP_STATUS_BUSY_HERE}), telephony.ErrBusy},
		"busy everywhere": {xtwirp.ToError(&livekit.SIPStatus{Code: livekit.SIPStatusCode_SIP_STATUS_GLOBAL_BUSY_EVERYWHERE}), telephony.ErrBusy},
		"unavailable":     {xtwirp.ToError(&livekit.SIPStatus{Code: livekit.SIPStatusCode_SIP_STATUS_TEMPORARILY_UNAVAILABLE}), telephony.ErrNoAnswer},
		"request timeout": {xtwirp.ToError(&livekit.SIPStatus{Code: livekit.SIPStatusCode_SIP_STATUS_REQUEST_TIMEOUT}), telephony.ErrNoAnswer},
		"ringing timeout": {twirp.NewError(twirp.Canceled, "sip request timed out"), telephony.ErrNoAnswer},
		"declined":        {xtwirp.ToError(&livekit.SIPStatus{Code: livekit.SIPStatusCode_SIP_STATUS_GLOBAL_DECLINE}), telephony.ErrDeclined},
	} {
		t.Run(name, func(t *testing.T) {
			// Start with a dial that fails
			fake := &fakeLiveKit{dialErr: test.dialErr}

			// Check the reason
			if _, err := dial(t.Context(), newTestService(t, fake, &fakeRoom{})); !errors.Is(err, test.expected) {
				t.Errorf("expected %v, got %v", test.expected, err)
			}
		})
	}
}

func TestDialReportsOtherFailures(t *testing.T) {
	// Start with a number that does not exist
	fake := &fakeLiveKit{dialErr: xtwirp.ToError(&livekit.SIPStatus{Code: livekit.SIPStatusCode_SIP_STATUS_NOTFOUND})}

	// Dial the participant
	_, err := dial(t.Context(), newTestService(t, fake, &fakeRoom{}))
	if err == nil {
		t.Fatal("expected a dial error")
	}

	// Check no other reason was given
	if errors.Is(err, telephony.ErrBusy) || errors.Is(err, telephony.ErrNoAnswer) || errors.Is(err, telephony.ErrDeclined) {
		t.Errorf("expected only a dial error, got %v", err)
	}
}

func TestDialHangsUpWhenAudioDoesNotStart(t *testing.T) {
	// Start with audio that does not start
	fake := &fakeLiveKit{}
	room := &fakeRoom{readyErr: errors.New("no audio")}

	// Dial the participant
	if _, err := dial(t.Context(), newTestService(t, fake, room)); err == nil {
		t.Fatal("expected a dial error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, room.identities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP])
}

func TestDialHangsUpWhenTimeRunsOut(t *testing.T) {
	// Start with no time left
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fake := &fakeLiveKit{}
	room := &fakeRoom{}

	// Dial the participant
	if _, err := dial(ctx, newTestService(t, fake, room)); err == nil {
		t.Fatal("expected a dial error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, room.identities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP])
}

func TestDialCallsNobodyWhenAgentCannotJoin(t *testing.T) {
	// Start with an agent that cannot join
	fake := &fakeLiveKit{}
	room := &fakeRoom{joinErr: errors.New("join failed")}

	// Dial the participant
	if _, err := dial(t.Context(), newTestService(t, fake, room)); err == nil {
		t.Fatal("expected a dial error")
	}

	// Check nobody was dialed or removed
	if len(fake.dialed) != 0 || len(fake.removed) != 0 {
		t.Errorf("expected no participant to dial or remove, got %v and %v", fake.dialed, fake.removed)
	}
}

func TestAttachDescribesCall(t *testing.T) {
	// Start with a participant who called us
	fake := &fakeLiveKit{participant: newParticipant()}
	room := &fakeRoom{}

	// Join the call
	call, err := attach(t.Context(), newTestService(t, fake, room))
	if err != nil {
		t.Fatal(err)
	}

	// Check the agent has its own identity
	agentID := room.identities[callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT]
	if agentID == "" {
		t.Error("expected the agent to have an identity")
	}

	// Check the call's details
	expected := telephony.Info{
		SIPCallID: testSIPCallID,
		Direction: telephony.Inbound,
		From:      testParticipantNumber,
		To:        testNumber,
		RoomName:  testRoomName,
		ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   testParticipantID,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: agentID,
		},
	}
	if !reflect.DeepEqual(call.Info(), expected) {
		t.Errorf("expected %+v, got %+v", expected, call.Info())
	}

	// Check nobody was dialed or removed
	if len(fake.dialed) != 0 || len(fake.removed) != 0 {
		t.Errorf("expected no participant to dial or remove, got %v and %v", fake.dialed, fake.removed)
	}
}

func TestAttachHangsUpWhenLookupFails(t *testing.T) {
	// Start with a participant who cannot be found
	fake := &fakeLiveKit{lookupErr: twirp.NewError(twirp.Unavailable, "test error")}
	room := &fakeRoom{}

	// Join the call
	if _, err := attach(t.Context(), newTestService(t, fake, room)); err == nil {
		t.Fatal("expected an attach error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, testParticipantID)
}

func TestAttachHangsUpWhenAgentCannotJoin(t *testing.T) {
	// Start with an agent that cannot join
	fake := &fakeLiveKit{participant: newParticipant()}
	room := &fakeRoom{joinErr: errors.New("join failed")}

	// Join the call
	if _, err := attach(t.Context(), newTestService(t, fake, room)); err == nil {
		t.Fatal("expected an attach error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, testParticipantID)
}

func TestAttachHangsUpWhenAudioDoesNotStart(t *testing.T) {
	// Start with audio that does not start
	fake := &fakeLiveKit{participant: newParticipant()}
	room := &fakeRoom{readyErr: errors.New("no audio")}

	// Join the call
	if _, err := attach(t.Context(), newTestService(t, fake, room)); err == nil {
		t.Fatal("expected an attach error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, testParticipantID)
}

func TestAttachHangsUpWhenTimeRunsOut(t *testing.T) {
	// Start with no time left
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fake := &fakeLiveKit{participant: newParticipant()}
	room := &fakeRoom{}

	// Join the call
	if _, err := attach(ctx, newTestService(t, fake, room)); err == nil {
		t.Fatal("expected an attach error")
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, testParticipantID)
}

func TestAttachRejectsOtherParticipants(t *testing.T) {
	// Start with a participant who is not a phone call
	participant := newParticipant()
	participant.Kind = livekit.ParticipantInfo_STANDARD
	fake := &fakeLiveKit{participant: participant}

	// Join the call
	_, err := attach(t.Context(), newTestService(t, fake, &fakeRoom{}))

	// Check the error says why
	if err == nil || !strings.Contains(err.Error(), "not a phone call") {
		t.Fatalf("expected a not-a-phone-call error, got %v", err)
	}

	// Check the participant was left alone
	if len(fake.removed) != 0 {
		t.Errorf("expected no participant to be removed, got %v", fake.removed)
	}
}

func TestSendDTMFPressesKeys(t *testing.T) {
	// Start a call
	room := &fakeRoom{}
	call, err := dial(t.Context(), newTestService(t, &fakeLiveKit{}, room))
	if err != nil {
		t.Fatal(err)
	}

	// Press every kind of key
	if err := call.SendDTMF(t.Context(), "09*#ABCD"); err != nil {
		t.Fatal(err)
	}

	// Check each key's DTMF code was sent
	if expected := []uint32{0, 9, 10, 11, 12, 13, 14, 15}; !slices.Equal(room.codes, expected) {
		t.Errorf("expected codes %v, got %v", expected, room.codes)
	}

	// Check each key's character was sent
	if expected := []string{"0", "9", "*", "#", "A", "B", "C", "D"}; !slices.Equal(room.digits, expected) {
		t.Errorf("expected digits %v, got %v", expected, room.digits)
	}
}

func TestSendDTMFRejectsInvalidKeyBeforeSending(t *testing.T) {
	// Start a call
	room := &fakeRoom{}
	call, err := dial(t.Context(), newTestService(t, &fakeLiveKit{}, room))
	if err != nil {
		t.Fatal(err)
	}

	// Press two valid keys and an invalid one
	if err := call.SendDTMF(t.Context(), "12x"); err == nil {
		t.Fatal("expected an error for an invalid key")
	}

	// Check no keys were sent
	if len(room.digits) != 0 {
		t.Errorf("expected no digits to be sent, got %v", room.digits)
	}
}

func TestEndHangsUp(t *testing.T) {
	// Start a call
	fake := &fakeLiveKit{}
	room := &fakeRoom{}
	call, err := dial(t.Context(), newTestService(t, fake, room))
	if err != nil {
		t.Fatal(err)
	}

	// End the call
	if err := call.End(t.Context()); err != nil {
		t.Fatal(err)
	}

	// Check nobody is left in the room
	expectHangUp(t, fake, room, call.Info().ParticipantIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP])
}

func TestEndSucceedsWhenParticipantAlreadyLeft(t *testing.T) {
	// Start a call that the participant already left
	fake := &fakeLiveKit{removeErr: twirp.NotFoundError("test error")}
	call, err := dial(t.Context(), newTestService(t, fake, &fakeRoom{}))
	if err != nil {
		t.Fatal(err)
	}

	// End the call
	if err := call.End(t.Context()); err != nil {
		t.Fatalf("expected a hung-up call to end without error, got %v", err)
	}
}
