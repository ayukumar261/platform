package inbound

import (
	// Standard Library
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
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
	testAPIKey            = "test-api-key"
	testAPISecret         = "test-api-secret"
	testEventID           = "EV_test"
	testParticipantID     = "participant-test"
	testParticipantNumber = "+15551234567"
	testRoomName          = "call_" + testParticipantNumber + "_aB3xYz9QkLmN"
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

	// Sign the body's checksum with the secret
	checksum := sha256.Sum256(body)
	token, err := auth.NewAccessToken(testAPIKey, secret).
		SetSha256(base64.StdEncoding.EncodeToString(checksum[:])).
		ToJWT()
	if err != nil {
		t.Fatal(err)
	}

	// Post the signed event
	request := httptest.NewRequest(http.MethodPost, "/livekit/webhook", bytes.NewReader(body))
	request.Header.Set("Authorization", token)
	response := httptest.NewRecorder()
	hook.handler.ServeHTTP(response, request)
	return response.Code
}

// newParticipantJoinedEvent returns the event LiveKit sends when the dispatch
// rule places a participant in testRoomName.
//
// Returns:
//   - a participant_joined event that the webhook answers
func newParticipantJoinedEvent() *livekit.WebhookEvent {
	return &livekit.WebhookEvent{
		Id:    testEventID,
		Event: webhook.EventParticipantJoined,
		Room:  &livekit.Room{Name: testRoomName},
		Participant: &livekit.ParticipantInfo{
			Identity: testParticipantID,
			Kind:     livekit.ParticipantInfo_SIP,
			Attributes: map[string]string{
				livekit.AttrSIPDispatchRuleID: testRuleID,
				livekit.AttrSIPPhoneNumber:    testParticipantNumber,
				livekit.AttrSIPTrunkNumber:    phoneNumber,
			},
		},
	}
}

func TestWebhookAnswersParticipantInCallRoom(t *testing.T) {
	// Send the event for an inbound call
	hook := newTestWebhook()
	if status := hook.send(t, newParticipantJoinedEvent(), testAPISecret); status != http.StatusOK {
		t.Fatalf("expected status 200, got %d", status)
	}

	// Check the webhook answered that call
	expected := telephony.InboundRequest{
		From:                testParticipantNumber,
		To:                  phoneNumber,
		RoomName:            testRoomName,
		ParticipantIdentity: testParticipantID,
	}
	if len(hook.answered) != 1 || hook.answered[0] != expected {
		t.Fatalf("expected to answer %+v, got %+v", expected, hook.answered)
	}
}

func TestWebhookAnswersRetriedWebhookOnce(t *testing.T) {
	// Send the same event twice
	hook := newTestWebhook()
	hook.send(t, newParticipantJoinedEvent(), testAPISecret)
	hook.send(t, newParticipantJoinedEvent(), testAPISecret)

	// Check the call was answered once
	if len(hook.answered) != 1 {
		t.Fatalf("expected one answer, got %+v", hook.answered)
	}
}

func TestWebhookIgnoresOtherEvents(t *testing.T) {
	// List the change that makes each event ignored
	for name, change := range map[string]func(*livekit.WebhookEvent){
		"agent joins":                        func(e *livekit.WebhookEvent) { e.Participant.Kind = livekit.ParticipantInfo_STANDARD },
		"participant joins another room":     func(e *livekit.WebhookEvent) { e.Room.Name = "meeting-test" },
		"participant joins an outbound call": func(e *livekit.WebhookEvent) { delete(e.Participant.Attributes, livekit.AttrSIPDispatchRuleID) },
		"participant leaves":                 func(e *livekit.WebhookEvent) { e.Event = webhook.EventParticipantLeft },
	} {
		t.Run(name, func(t *testing.T) {
			// Change a normal event
			event := newParticipantJoinedEvent()
			change(event)

			// Send the changed event
			hook := newTestWebhook()
			if status := hook.send(t, event, testAPISecret); status != http.StatusOK {
				t.Fatalf("expected status 200, got %d", status)
			}

			// Check no call was answered
			if len(hook.answered) != 0 {
				t.Fatalf("expected no answer, got %+v", hook.answered)
			}
		})
	}
}

func TestWebhookRejectsWrongSignature(t *testing.T) {
	// Sign with the wrong secret
	hook := newTestWebhook()
	if status := hook.send(t, newParticipantJoinedEvent(), "wrong-secret"); status != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", status)
	}

	// Check no call was answered
	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}

func TestWebhookRejectsOtherMethods(t *testing.T) {
	// Send a GET request
	hook := newTestWebhook()
	response := httptest.NewRecorder()
	hook.handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/livekit/webhook", nil))

	// Check the response says to use POST
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("expected 405 with Allow: POST, got %d %v", response.Code, response.Header())
	}

	// Check no call was answered
	if len(hook.answered) != 0 {
		t.Fatalf("expected no answer, got %+v", hook.answered)
	}
}
