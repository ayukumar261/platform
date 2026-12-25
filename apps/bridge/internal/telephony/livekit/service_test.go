package livekit

import (
	// Standard Library
	"context"
	"errors"
	"io"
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

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// Constants
const (
	testSIPCallID     = "SCL_test"
	testRoomName      = "call_test"
	testParticipantID = "sip-caller"
)

type fakeLiveKit struct {
	t                *testing.T
	participant      *livekit.ParticipantInfo
	participantFails bool
	dialFails        bool
	participantGone  bool
	dialed           []*livekit.CreateSIPParticipantRequest
	removed          []*livekit.RoomParticipantIdentity
}

// ServeHTTP answers the SIP and room requests that Service makes, like LiveKit does.
//
// It records each dial and removal, and fails them when participantFails,
// dialFails, or participantGone is set.
//
// Parameters:
//   - w: receives the encoded response
//   - r: the SIP or room request
func (f *fakeLiveKit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var response proto.Message

	// Dial the participant
	if r.URL.Path == "/twirp/livekit.SIP/CreateSIPParticipant" {
		request := &livekit.CreateSIPParticipantRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			f.t.Error(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f.dialed = append(f.dialed, request)
		if f.dialFails {
			twirpError(f.t, w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		response = &livekit.SIPParticipantInfo{SipCallId: testSIPCallID}
	}

	// Look up the participant in the room
	if r.URL.Path == "/twirp/livekit.RoomService/GetParticipant" {
		if f.participantFails {
			twirpError(f.t, w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		response = f.participant
	}

	// Hang up the call
	if r.URL.Path == "/twirp/livekit.RoomService/RemoveParticipant" {
		request := &livekit.RoomParticipantIdentity{}
		if err := proto.Unmarshal(body, request); err != nil {
			f.t.Error(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f.removed = append(f.removed, request)
		if f.participantGone {
			twirpError(f.t, w, http.StatusNotFound, "not_found")
			return
		}
		response = &livekit.RemoveParticipantResponse{}
	}

	// Reject any other request
	if response == nil {
		http.NotFound(w, r)
		return
	}

	encoded, err := proto.Marshal(response)
	if err != nil {
		f.t.Error(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/protobuf")
	if _, err := w.Write(encoded); err != nil {
		f.t.Errorf("write response: %v", err)
	}
}

// twirpError replies with a Twirp error, as LiveKit does.
//
// Parameters:
//   - t: reports a failed write
//   - w: receives the error
//   - status: the HTTP status code
//   - code: the Twirp error code, such as "not_found"
func twirpError(t *testing.T, w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, `{"code":"`+code+`","msg":"test error"}`); err != nil {
		t.Errorf("write error response: %v", err)
	}
}

type fakeMedia struct {
	readyErr error
	codes    []uint32
	digits   []string
	done     chan struct{}
}

// ReadAudio returns io.EOF, as if the call had ended.
//
// Returns:
//   - nil, because there is no audio
//   - io.EOF, always
func (m *fakeMedia) ReadAudio(context.Context) ([]byte, error) { return nil, io.EOF }

// WriteAudio drops the audio.
//
// Returns:
//   - nil, always
func (m *fakeMedia) WriteAudio(context.Context, []byte) error { return nil }

// ClearAudio does nothing.
//
// Returns:
//   - nil, always
func (m *fakeMedia) ClearAudio(context.Context) error { return nil }

// DrainAudio does nothing.
//
// Returns:
//   - nil, always
func (m *fakeMedia) DrainAudio(context.Context) error { return nil }

// WaitReady pretends the participant can hear the agent.
//
// Returns:
//   - readyErr, which is nil unless the test sets it
func (m *fakeMedia) WaitReady(context.Context) error { return m.readyErr }

// Done closes once the service leaves the room.
//
// Returns:
//   - a channel that closes once the service leaves the room
func (m *fakeMedia) Done() <-chan struct{} { return m.done }

// Err returns nil, because the fake room never fails.
//
// Returns:
//   - nil, always
func (m *fakeMedia) Err() error { return nil }

// SendDigit records the digit.
//
// Parameters:
//   - code: the digit's DTMF code to record
//   - digit: the digit's character to record
//
// Returns:
//   - nil, always
func (m *fakeMedia) SendDigit(code uint32, digit string) error {
	m.codes = append(m.codes, code)
	m.digits = append(m.digits, digit)
	return nil
}

// Close leaves the room.
func (m *fakeMedia) Close() {
	if !m.closed() {
		close(m.done)
	}
}

// closed reports whether the service left the room.
//
// Returns:
//   - true once the service has left the room
func (m *fakeMedia) closed() bool {
	select {
	case <-m.done:
		return true
	default:
		return false
	}
}

// newParticipant returns the participant that LiveKit SIP creates for a caller.
//
// Returns:
//   - a SIP participant with the test call ID
func newParticipant() *livekit.ParticipantInfo {
	return &livekit.ParticipantInfo{
		Identity: testParticipantID,
		Kind:     livekit.ParticipantInfo_SIP,
		Attributes: map[string]string{
			livekit.AttrSIPCallID: testSIPCallID,
		},
	}
}

// testService returns a service that uses fake for requests and media for rooms.
//
// Parameters:
//   - t: closes the server when the test ends
//   - fake: answers the SIP and room requests
//   - media: stands in for every room the service joins
//
// Returns:
//   - a service that never contacts LiveKit
func testService(t *testing.T, fake *fakeLiveKit, media *fakeMedia) *Service {
	t.Helper()
	fake.t = t
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	media.done = make(chan struct{})
	service := New(server.URL, "test-api-key", "test-api-secret", nil)
	service.join = func(context.Context, string, map[callsv1.ParticipantKind]string) (transport, error) {
		return media, nil
	}
	return service
}

// dial places a test call to +15550000003.
//
// Parameters:
//   - t: cancels the dial when the test ends
//   - service: the service that places the call
//
// Returns:
//   - the answered call
//   - the error from Dial
func dial(t *testing.T, service *Service) (telephony.Call, error) {
	t.Helper()
	return service.Dial(t.Context(), telephony.OutboundRequest{
		TrunkID:  "ST_test",
		From:     "+15550000001",
		To:       "+15550000003",
		RoomName: testRoomName,
	})
}

func TestDialPlacesCall(t *testing.T) {
	fake := &fakeLiveKit{}
	call, err := dial(t, testService(t, fake, &fakeMedia{}))
	if err != nil {
		t.Fatal(err)
	}

	if len(fake.dialed) != 1 {
		t.Fatalf("expected one call, got %d", len(fake.dialed))
	}
	request := fake.dialed[0]
	if request.SipTrunkId != "ST_test" || request.SipNumber != "+15550000001" || request.SipCallTo != "+15550000003" {
		t.Errorf("unexpected trunk or numbers: %v", request)
	}
	if request.RoomName != testRoomName || request.ParticipantIdentity != call.Info().ParticipantIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP] {
		t.Errorf("unexpected room or identity: %v", request)
	}
	if !request.WaitUntilAnswered {
		t.Error("expected to wait until the call is answered")
	}

	info := call.Info()
	if info.SIPCallID != testSIPCallID || info.Direction != telephony.Outbound {
		t.Errorf("unexpected call info: %+v", info)
	}
}

func TestDialHangsUpWhenDialFails(t *testing.T) {
	fake := &fakeLiveKit{dialFails: true}
	media := &fakeMedia{}
	if _, err := dial(t, testService(t, fake, media)); err == nil {
		t.Fatal("expected a dial error")
	}

	if len(fake.removed) != 1 || fake.removed[0].Identity != fake.dialed[0].ParticipantIdentity {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
	if !media.closed() {
		t.Error("expected the agent to leave the room")
	}
}

func TestDialHangsUpWhenAudioFails(t *testing.T) {
	fake := &fakeLiveKit{}
	media := &fakeMedia{readyErr: errors.New("no audio")}
	if _, err := dial(t, testService(t, fake, media)); err == nil {
		t.Fatal("expected an audio error")
	}

	if len(fake.removed) != 1 {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
	if !media.closed() {
		t.Error("expected the agent to leave the room")
	}
}

func TestDialSkipsDialWhenJoinFails(t *testing.T) {
	fake := &fakeLiveKit{}
	service := testService(t, fake, &fakeMedia{})
	service.join = func(context.Context, string, map[callsv1.ParticipantKind]string) (transport, error) {
		return nil, errors.New("join failed")
	}

	if _, err := dial(t, service); err == nil {
		t.Fatal("expected a join error")
	}

	if len(fake.dialed) != 0 || len(fake.removed) != 0 {
		t.Errorf("expected no participant to dial or remove, got %v and %v", fake.dialed, fake.removed)
	}
}

func TestDialHangsUpWhenTheAttemptHasExpired(t *testing.T) {
	fake := &fakeLiveKit{}
	media := &fakeMedia{}
	service := testService(t, fake, media)

	// The setup deadline expired before anyone answered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := service.Dial(ctx, telephony.OutboundRequest{TrunkID: "ST_test", To: "+15550000003", RoomName: testRoomName})
	if err == nil {
		t.Fatal("expected a dial error")
	}

	if len(fake.removed) != 1 || fake.removed[0].Room != testRoomName {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
	if !media.closed() {
		t.Error("expected the agent to leave the room")
	}
}

func TestAttachDescribesCall(t *testing.T) {
	fake := &fakeLiveKit{participant: newParticipant()}
	media := &fakeMedia{}
	service := testService(t, fake, media)

	// Keep the identities that the agent joins the room with
	var identities map[callsv1.ParticipantKind]string
	service.join = func(_ context.Context, _ string, joined map[callsv1.ParticipantKind]string) (transport, error) {
		identities = joined
		return media, nil
	}

	call, err := service.Attach(t.Context(), telephony.InboundRequest{
		From:                "+15550000001",
		To:                  "+15550000002",
		RoomName:            testRoomName,
		ParticipantIdentity: testParticipantID,
	})
	if err != nil {
		t.Fatal(err)
	}

	agentIdentity := identities[callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT]
	expected := telephony.Info{
		SIPCallID: testSIPCallID,
		Direction: telephony.Inbound,
		From:      "+15550000001",
		To:        "+15550000002",
		RoomName:  testRoomName,
		ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   testParticipantID,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: agentIdentity,
		},
	}
	if agentIdentity == "" || !reflect.DeepEqual(call.Info(), expected) {
		t.Errorf("expected %+v, got %+v", expected, call.Info())
	}
	if len(fake.dialed) != 0 {
		t.Error("expected no outbound call")
	}
	if len(fake.removed) != 0 {
		t.Errorf("expected the caller to stay on the line, got %v", fake.removed)
	}
}

func TestAttachHangsUpWhenParticipantLookupFails(t *testing.T) {
	fake := &fakeLiveKit{participantFails: true}
	service := testService(t, fake, &fakeMedia{})

	_, err := service.Attach(t.Context(), telephony.InboundRequest{RoomName: testRoomName, ParticipantIdentity: testParticipantID})
	if err == nil {
		t.Fatal("expected a participant error")
	}

	if len(fake.removed) != 1 || fake.removed[0].Identity != testParticipantID {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
}

func TestAttachHangsUpWhenJoinFails(t *testing.T) {
	fake := &fakeLiveKit{participant: newParticipant()}
	service := testService(t, fake, &fakeMedia{})
	service.join = func(context.Context, string, map[callsv1.ParticipantKind]string) (transport, error) {
		return nil, errors.New("join failed")
	}

	_, err := service.Attach(t.Context(), telephony.InboundRequest{RoomName: testRoomName, ParticipantIdentity: testParticipantID})
	if err == nil {
		t.Fatal("expected a join error")
	}

	if len(fake.removed) != 1 || fake.removed[0].Identity != testParticipantID {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
}

func TestAttachHangsUpWhenAudioFails(t *testing.T) {
	fake := &fakeLiveKit{participant: newParticipant()}
	media := &fakeMedia{readyErr: errors.New("no audio")}
	service := testService(t, fake, media)

	_, err := service.Attach(t.Context(), telephony.InboundRequest{RoomName: testRoomName, ParticipantIdentity: testParticipantID})
	if err == nil {
		t.Fatal("expected an audio error")
	}

	if len(fake.removed) != 1 || fake.removed[0].Identity != testParticipantID {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
	if !media.closed() {
		t.Error("expected the agent to leave the room")
	}
}

func TestAttachRejectsOtherParticipants(t *testing.T) {
	participant := newParticipant()
	participant.Kind = livekit.ParticipantInfo_STANDARD
	service := testService(t, &fakeLiveKit{participant: participant}, &fakeMedia{})

	_, err := service.Attach(t.Context(), telephony.InboundRequest{RoomName: testRoomName, ParticipantIdentity: testParticipantID})
	if err == nil || !strings.Contains(err.Error(), "not a phone call") {
		t.Fatalf("expected a not-a-phone-call error, got %v", err)
	}
}

func TestSendDTMFPressesKeys(t *testing.T) {
	media := &fakeMedia{}
	call, err := dial(t, testService(t, &fakeLiveKit{}, media))
	if err != nil {
		t.Fatal(err)
	}

	if err := call.SendDTMF(t.Context(), "09*#ABCD"); err != nil {
		t.Fatal(err)
	}

	if expected := []uint32{0, 9, 10, 11, 12, 13, 14, 15}; !slices.Equal(media.codes, expected) {
		t.Errorf("expected codes %v, got %v", expected, media.codes)
	}
	if expected := []string{"0", "9", "*", "#", "A", "B", "C", "D"}; !slices.Equal(media.digits, expected) {
		t.Errorf("expected digits %v, got %v", expected, media.digits)
	}
}

func TestSendDTMFRejectsInvalidKeyBeforeSending(t *testing.T) {
	media := &fakeMedia{}
	call, err := dial(t, testService(t, &fakeLiveKit{}, media))
	if err != nil {
		t.Fatal(err)
	}

	if err := call.SendDTMF(t.Context(), "12x"); err == nil {
		t.Fatal("expected an error for an invalid key")
	}
	if len(media.digits) != 0 {
		t.Errorf("expected no digits to be sent, got %v", media.digits)
	}
}

func TestEndRemovesParticipantAndLeavesRoom(t *testing.T) {
	fake := &fakeLiveKit{}
	media := &fakeMedia{}
	call, err := dial(t, testService(t, fake, media))
	if err != nil {
		t.Fatal(err)
	}

	if err := call.End(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(fake.removed) != 1 {
		t.Fatalf("expected one removal, got %v", fake.removed)
	}
	if removed := fake.removed[0]; removed.Room != testRoomName || removed.Identity != call.Info().ParticipantIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP] {
		t.Errorf("expected only the participant to be removed, got %v", removed)
	}
	if !media.closed() {
		t.Error("expected the agent to leave the room")
	}
}

func TestEndSucceedsWhenParticipantAlreadyLeft(t *testing.T) {
	fake := &fakeLiveKit{}
	call, err := dial(t, testService(t, fake, &fakeMedia{}))
	if err != nil {
		t.Fatal(err)
	}

	fake.participantGone = true
	if err := call.End(t.Context()); err != nil {
		t.Fatalf("expected a hung-up call to end without error, got %v", err)
	}
}

func TestAttachHangsUpWhenTheAttemptHasExpired(t *testing.T) {
	fake := &fakeLiveKit{participant: newParticipant()}
	service := testService(t, fake, &fakeMedia{})

	// The setup deadline expired before the participant could be removed
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := service.Attach(ctx, telephony.InboundRequest{RoomName: testRoomName, ParticipantIdentity: testParticipantID})
	if err == nil {
		t.Fatal("expected a participant error")
	}

	if len(fake.removed) != 1 || fake.removed[0].Identity != testParticipantID {
		t.Errorf("expected the participant to be removed, got %v", fake.removed)
	}
}
