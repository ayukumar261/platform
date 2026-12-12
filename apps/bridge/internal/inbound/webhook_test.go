package inbound

import (
	// Standard Library
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	// Internal
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"

	// LiveKit
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"

	// Protobuf
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Constants
const (
	testAPIKey    = "test-api-key"
	testAPISecret = "test-api-secret"
	testEventID   = "EV_test"
	testCreatedAt = 1720000000
	testRoomName  = "call_+15551234567_aB3xYz9QkLmN"
	testJoinedID  = "713d5a06-6ac9-5d99-8ee2-47d3782b1288"
	testLeftID    = "d89156b1-6270-532c-9901-893243a40034"
)

type testWebhook struct {
	handler   http.Handler
	answered  []telephony.InboundRequest
	published []*callsv1.CallEvent
}

// newTestWebhook makes a webhook that keeps the calls it answers and the
// events it publishes.
//
// Returns:
//   - the webhook
func newTestWebhook() *testWebhook {
	hook := &testWebhook{}
	answer := func(request telephony.InboundRequest) {
		hook.answered = append(hook.answered, request)
	}
	publish := func(event *callsv1.CallEvent) {
		hook.published = append(hook.published, event)
	}
	hook.handler = Webhook(auth.NewSimpleKeyProvider(testAPIKey, testAPISecret), answer, publish)
	return hook
}

// send signs an event and posts it to the webhook.
//
// Parameters:
//   - t: fails the test if the event cannot be signed
//   - event: the webhook event to send
//   - secret: the API secret that signs the event
//
// Returns:
//   - the HTTP status code
func (hook *testWebhook) send(t *testing.T, event *livekit.WebhookEvent, secret string) int {
	t.Helper()
	body, err := protojson.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}

	// Sign a checksum of the body with the API secret
	checksum := sha256.Sum256(body)
	token, err := auth.NewAccessToken(testAPIKey, secret).
		SetSha256(base64.StdEncoding.EncodeToString(checksum[:])).
		ToJWT()
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/livekit/webhook", bytes.NewReader(body))
	request.Header.Set("Authorization", token)

	response := httptest.NewRecorder()
	hook.handler.ServeHTTP(response, request)
	return response.Code
}

// phoneJoined returns the event LiveKit sends when the dispatch rule places a
// phone in a room.
//
// Parameters:
//   - roomName: the room the phone joins
//
// Returns:
//   - a participant_joined event for a SIP caller
func phoneJoined(roomName string) *livekit.WebhookEvent {
	return &livekit.WebhookEvent{
		Id:        testEventID,
		CreatedAt: testCreatedAt,
		Event:     webhook.EventParticipantJoined,
		Room:      &livekit.Room{Name: roomName},
		Participant: &livekit.ParticipantInfo{
			Identity: "sip_caller",
			Kind:     livekit.ParticipantInfo_SIP,
			Attributes: map[string]string{
				livekit.AttrSIPDispatchRuleID: testRuleID,
				livekit.AttrSIPPhoneNumber:    "+15551234567",
				livekit.AttrSIPTrunkNumber:    "+16692011081",
			},
		},
	}
}

// agentEvent returns the event LiveKit sends when the bridge's agent joins or
// leaves a room.
//
// Parameters:
//   - kind: the webhook's event, such as participant_left
//
// Returns:
//   - the event for an agent in testRoomName
func agentEvent(kind string) *livekit.WebhookEvent {
	return &livekit.WebhookEvent{
		Id:          testEventID,
		CreatedAt:   testCreatedAt,
		Event:       kind,
		Room:        &livekit.Room{Name: testRoomName},
		Participant: &livekit.ParticipantInfo{Identity: "agent-42", Kind: livekit.ParticipantInfo_STANDARD},
	}
}

// expectPublished fails the test unless the webhook published exactly expected.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - hook: the webhook under test
//   - expected: the one event it should have published
func expectPublished(t *testing.T, hook *testWebhook, expected *callsv1.CallEvent) {
	t.Helper()
	if len(hook.published) != 1 || !proto.Equal(hook.published[0], expected) {
		t.Fatalf("expected %v, got %v", expected, hook.published)
	}
}

func TestWebhookAnswersPhoneInCallRoom(t *testing.T) {
	hook := newTestWebhook()

	if status := hook.send(t, phoneJoined(testRoomName), testAPISecret); status != http.StatusOK {
		t.Fatalf("expected status 200, got %d", status)
	}

	expected := telephony.InboundRequest{
		From:                "+15551234567",
		To:                  "+16692011081",
		RoomName:            testRoomName,
		ParticipantIdentity: "sip_caller",
	}
	if len(hook.answered) != 1 || hook.answered[0] != expected {
		t.Fatalf("expected to answer %+v, got %+v", expected, hook.answered)
	}
}

func TestWebhookAnswersRetriedWebhookOnce(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, phoneJoined(testRoomName), testAPISecret)
	hook.send(t, phoneJoined(testRoomName), testAPISecret)

	if len(hook.answered) != 1 {
		t.Fatalf("expected one answer, got %+v", hook.answered)
	}
}

func TestWebhookPublishesRetriedWebhookWithSameID(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, phoneJoined(testRoomName), testAPISecret)
	hook.send(t, phoneJoined(testRoomName), testAPISecret)

	if len(hook.published) != 2 {
		t.Fatalf("expected two published deliveries, got %d", len(hook.published))
	}
	firstID := hook.published[0].GetId()
	if _, err := uuid.Parse(firstID); err != nil {
		t.Fatalf("expected a UUID event ID, got %q: %v", firstID, err)
	}
	if secondID := hook.published[1].GetId(); secondID != firstID {
		t.Errorf("expected the same event ID twice, got %q then %q", firstID, secondID)
	}
}

func TestWebhookIgnoresAgentJoining(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, agentEvent(webhook.EventParticipantJoined), testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresPhoneInOtherRoom(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, phoneJoined("meeting-test"), testAPISecret)

	if len(hook.answered) != 0 || len(hook.published) != 0 {
		t.Fatalf("expected no answer or event, got %+v and %v", hook.answered, hook.published)
	}
}

func TestWebhookIgnoresOutboundPhone(t *testing.T) {
	hook := newTestWebhook()
	event := phoneJoined(testRoomName)
	delete(event.Participant.Attributes, livekit.AttrSIPDispatchRuleID)

	hook.send(t, event, testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresOtherEvents(t *testing.T) {
	hook := newTestWebhook()
	event := phoneJoined(testRoomName)
	event.Event = webhook.EventParticipantLeft

	hook.send(t, event, testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookPublishesPhoneJoining(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, phoneJoined(testRoomName), testAPISecret)

	expectPublished(t, hook, &callsv1.CallEvent{
		Id:         testJoinedID,
		CallId:     telephony.CallID(testRoomName),
		OccurredAt: timestamppb.New(time.Unix(testCreatedAt, 0)),
		Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
			ParticipantId: "sip_caller",
			Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_SIP,
		}},
	})
}

func TestWebhookPublishesAgentJoining(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, agentEvent(webhook.EventParticipantJoined), testAPISecret)

	expectPublished(t, hook, &callsv1.CallEvent{
		Id:         testJoinedID,
		CallId:     telephony.CallID(testRoomName),
		OccurredAt: timestamppb.New(time.Unix(testCreatedAt, 0)),
		Event: &callsv1.CallEvent_ParticipantJoined{ParticipantJoined: &callsv1.ParticipantJoined{
			ParticipantId: "agent-42",
			Kind:          callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT,
		}},
	})
}

func TestWebhookPublishesAgentLeaving(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, agentEvent(webhook.EventParticipantLeft), testAPISecret)

	expectPublished(t, hook, &callsv1.CallEvent{
		Id:         testLeftID,
		CallId:     telephony.CallID(testRoomName),
		OccurredAt: timestamppb.New(time.Unix(testCreatedAt, 0)),
		Event: &callsv1.CallEvent_ParticipantLeft{ParticipantLeft: &callsv1.ParticipantLeft{
			ParticipantId: "agent-42",
		}},
	})
}

func TestWebhookRejectsWrongSignature(t *testing.T) {
	hook := newTestWebhook()

	if status := hook.send(t, phoneJoined(testRoomName), "wrong-secret"); status != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", status)
	}
	if len(hook.answered) != 0 || len(hook.published) != 0 {
		t.Fatalf("expected no answer or event, got %+v and %v", hook.answered, hook.published)
	}
}

func TestWebhookRejectsOtherMethods(t *testing.T) {
	hook := newTestWebhook()
	response := httptest.NewRecorder()
	hook.handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/livekit/webhook", nil))

	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("expected 405 with Allow: POST, got %d %v", response.Code, response.Header())
	}
	if len(hook.answered) != 0 || len(hook.published) != 0 {
		t.Fatalf("expected no answer or event, got %+v and %v", hook.answered, hook.published)
	}
}

// captureLogs collects the default logger's output for one test.
//
// Parameters:
//   - t: restores the earlier logger when the test ends
//
// Returns:
//   - the buffer that receives the log lines
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

func TestWebhookLogsRejectedSignature(t *testing.T) {
	logs := captureLogs(t)

	// Sign with a secret that the bridge does not hold
	hook := newTestWebhook()
	if status := hook.send(t, phoneJoined(testRoomName), "other-secret"); status != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", status)
	}

	// Check that the log names the reason and the sender
	line := logs.String()
	for _, want := range []string{"level=WARN", `msg="Request rejected"`, "path=/livekit/webhook", "code=invalid_webhook", "error=", "remote=192.0.2.1"} {
		if !strings.Contains(line, want) {
			t.Fatalf("expected %q in the log line, got %q", want, line)
		}
	}
}
