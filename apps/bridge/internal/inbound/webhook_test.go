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
)

// sendWebhook signs an event and posts it to the webhook.
//
// Parameters:
//   - t: fails the test if the event cannot be signed
//   - event: the webhook event to send
//   - secret: the API secret that signs the event
//
// Returns:
//   - the HTTP status code
//   - the calls the webhook answered
func sendWebhook(t *testing.T, event *livekit.WebhookEvent, secret string) (int, []telephony.InboundRequest) {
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

	var answered []telephony.InboundRequest
	handler := Webhook(auth.NewSimpleKeyProvider(testAPIKey, testAPISecret), func(request telephony.InboundRequest) {
		answered = append(answered, request)
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code, answered
}

// phoneJoined returns the event LiveKit sends when a phone joins a room.
//
// Parameters:
//   - roomName: the room the phone joins
//
// Returns:
//   - a participant_joined event for a SIP caller
func phoneJoined(roomName string) *livekit.WebhookEvent {
	return &livekit.WebhookEvent{
		Event:       webhook.EventParticipantJoined,
		Room:        &livekit.Room{Name: roomName},
		Participant: &livekit.ParticipantInfo{Identity: "sip_caller", Kind: livekit.ParticipantInfo_SIP},
	}
}

func TestWebhookAnswersPhoneInCallRoom(t *testing.T) {
	status, answered := sendWebhook(t, phoneJoined("call_test"), testAPISecret)

	if status != http.StatusOK {
		t.Fatalf("expected status 200, got %d", status)
	}
	expected := telephony.InboundRequest{RoomName: "call_test", ParticipantIdentity: "sip_caller"}
	if len(answered) != 1 || answered[0] != expected {
		t.Fatalf("expected to answer %+v, got %+v", expected, answered)
	}
}

func TestWebhookIgnoresAgentJoining(t *testing.T) {
	event := phoneJoined("call_test")
	event.Participant.Kind = livekit.ParticipantInfo_STANDARD

	if _, answered := sendWebhook(t, event, testAPISecret); len(answered) != 0 {
		t.Fatalf("expected no answer, got %+v", answered)
	}
}

func TestWebhookIgnoresPhoneInOtherRoom(t *testing.T) {
	if _, answered := sendWebhook(t, phoneJoined("outbound-test"), testAPISecret); len(answered) != 0 {
		t.Fatalf("expected no answer, got %+v", answered)
	}
}

func TestWebhookIgnoresOtherEvents(t *testing.T) {
	event := phoneJoined("call_test")
	event.Event = webhook.EventParticipantLeft

	if _, answered := sendWebhook(t, event, testAPISecret); len(answered) != 0 {
		t.Fatalf("expected no answer, got %+v", answered)
	}
}

func TestWebhookRejectsWrongSignature(t *testing.T) {
	status, answered := sendWebhook(t, phoneJoined("call_test"), "wrong-secret")

	if status != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", status)
	}
	if len(answered) != 0 {
		t.Fatalf("expected no answer, got %+v", answered)
	}
}

func TestWebhookRejectsOtherMethods(t *testing.T) {
	handler := Webhook(auth.NewSimpleKeyProvider(testAPIKey, testAPISecret), func(request telephony.InboundRequest) {
		t.Errorf("answered a GET request: %+v", request)
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/livekit/webhook", nil))

	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("expected 405 with Allow: POST, got %d %v", response.Code, response.Header())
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
	status, answered := sendWebhook(t, phoneJoined("call_test"), "other-secret")
	if status != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", status)
	}
	if len(answered) != 0 {
		t.Fatalf("answered an unsigned webhook: %+v", answered)
	}

	// Check that the log names the reason and the sender
	line := logs.String()
	for _, want := range []string{"level=WARN", `msg="Request rejected"`, "path=/livekit/webhook", "code=invalid_webhook", "error=", "remote=192.0.2.1"} {
		if !strings.Contains(line, want) {
			t.Fatalf("expected %q in the log line, got %q", want, line)
		}
	}
}
