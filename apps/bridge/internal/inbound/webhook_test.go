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

	// Internal
	"bridge/internal/telephony"

	// LiveKit
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"

	// Protobuf
	"google.golang.org/protobuf/encoding/protojson"
)

// Constants
const (
	testAPIKey    = "test-api-key"
	testAPISecret = "test-api-secret"
	testEventID   = "EV_test"
	testRoomName  = "call_+15551234567_aB3xYz9QkLmN"
)

type testWebhook struct {
	handler  http.Handler
	answered []telephony.InboundRequest
}

// newTestWebhook makes a webhook that keeps the calls it answers.
//
// Returns:
//   - the webhook
func newTestWebhook() *testWebhook {
	hook := &testWebhook{}
	answer := func(request telephony.InboundRequest) {
		hook.answered = append(hook.answered, request)
	}
	hook.handler = Webhook(auth.NewSimpleKeyProvider(testAPIKey, testAPISecret), answer)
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

// participantJoined returns the event LiveKit sends when the dispatch rule
// places a participant in a room.
//
// Parameters:
//   - roomName: the room the participant joins
//
// Returns:
//   - a participant_joined event for a SIP caller
func participantJoined(roomName string) *livekit.WebhookEvent {
	return &livekit.WebhookEvent{
		Id:    testEventID,
		Event: webhook.EventParticipantJoined,
		Room:  &livekit.Room{Name: roomName},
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

func TestWebhookAnswersParticipantInCallRoom(t *testing.T) {
	hook := newTestWebhook()

	if status := hook.send(t, participantJoined(testRoomName), testAPISecret); status != http.StatusOK {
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

	hook.send(t, participantJoined(testRoomName), testAPISecret)
	hook.send(t, participantJoined(testRoomName), testAPISecret)

	if len(hook.answered) != 1 {
		t.Fatalf("expected one answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresAgentJoining(t *testing.T) {
	hook := newTestWebhook()

	event := participantJoined(testRoomName)
	event.Participant.Kind = livekit.ParticipantInfo_STANDARD

	hook.send(t, event, testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresParticipantInOtherRoom(t *testing.T) {
	hook := newTestWebhook()

	hook.send(t, participantJoined("meeting-test"), testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresOutboundParticipant(t *testing.T) {
	hook := newTestWebhook()
	event := participantJoined(testRoomName)
	delete(event.Participant.Attributes, livekit.AttrSIPDispatchRuleID)

	hook.send(t, event, testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresOtherEvents(t *testing.T) {
	hook := newTestWebhook()
	event := participantJoined(testRoomName)
	event.Event = webhook.EventParticipantLeft

	hook.send(t, event, testAPISecret)

	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookRejectsWrongSignature(t *testing.T) {
	hook := newTestWebhook()

	if status := hook.send(t, participantJoined(testRoomName), "wrong-secret"); status != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", status)
	}
	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookRejectsOtherMethods(t *testing.T) {
	hook := newTestWebhook()
	response := httptest.NewRecorder()
	hook.handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/livekit/webhook", nil))

	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("expected 405 with Allow: POST, got %d %v", response.Code, response.Header())
	}
	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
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
	if status := hook.send(t, participantJoined(testRoomName), "other-secret"); status != http.StatusUnauthorized {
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
