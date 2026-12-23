package outbound

import (
	// Standard Library
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	// Internal
	"bridge/internal/telephony"
)

// Constants
const (
	callID   = "7f89fb58-646e-44f1-b91c-a430c06bc912"
	callBody = `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","provider":"cartesia","providerAgentId":"agent_123"}`
)

// callRequest prepares a private request without contacting a carrier.
//
// Parameters:
//   - body: the JSON request body
//
// Returns:
//   - a POST /call request with the test token and a JSON content type
func callRequest(body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/call", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-bridge-token")
	request.Header.Set("Content-Type", "application/json")
	return request
}

func TestHandlerStartsAcceptedCall(t *testing.T) {
	var started []Request
	handler := NewHandler(t.Context(), "test-bridge-token", "cartesia", func(request Request) {
		started = append(started, request)
	})

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, callRequest(callBody))
	if response.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", response.Code, response.Body)
	}
	if response.Body.Len() != 0 {
		t.Fatalf("expected no body, got %s", response.Body)
	}
	if len(started) != 1 {
		t.Fatalf("expected one call, got %d", len(started))
	}
	expected := Request{RoomName: "call_+15551234567_" + callID, From: "+15550000000", To: "+15551234567", Carrier: "twilio", Provider: "cartesia", ProviderAgentID: "agent_123"}
	if started[0] != expected {
		t.Fatalf("expected %+v, got %+v", expected, started[0])
	}
	if got := telephony.CallID(started[0].RoomName); got != callID {
		t.Fatalf("expected call ID %q, got %q", callID, got)
	}
}

func TestHandlerRejectsRequestsBeforeDialing(t *testing.T) {
	for _, test := range []struct {
		name   string
		body   string
		header string
		value  string
		method string
		status int
	}{
		{name: "missing token", body: `{}`, header: "Authorization", status: 401},
		{name: "wrong token", body: `{`, header: "Authorization", value: "Bearer wrong", status: 401},
		{name: "wrong scheme", body: `{}`, header: "Authorization", value: "Basic test-bridge-token", status: 401},
		{name: "wrong method", method: "GET", status: 405},
		{name: "wrong content type", body: `{}`, header: "Content-Type", value: "text/plain", status: 415},
		{name: "unsupported encoding", body: `{}`, header: "Content-Encoding", value: "gzip", status: 415},
		{name: "unsupported charset", body: `{}`, header: "Content-Type", value: "application/json; charset=iso-8859-1", status: 415},
		{name: "empty body", status: 400},
		{name: "malformed JSON", body: `{`, status: 400},
		{name: "null", body: `null`, status: 400},
		{name: "array", body: `[]`, status: 400},
		{name: "missing call ID", body: `{"to":"+15551234567","provider":"cartesia","providerAgentId":"agent_123"}`, status: 400},
		{name: "malformed call ID", body: `{"callId":"wrong","to":"+15551234567","provider":"cartesia","providerAgentId":"agent_123"}`, status: 400},
		{name: "missing from number", body: `{"callId":"` + callID + `","carrier":"twilio","to":"+15551234567","provider":"cartesia","providerAgentId":"agent_123"}`, status: 400},
		{name: "missing carrier", body: `{"callId":"` + callID + `","from":"+15550000000","to":"+15551234567","provider":"cartesia","providerAgentId":"agent_123"}`, status: 400},
		{name: "unknown carrier", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"unknown","to":"+15551234567","provider":"cartesia","providerAgentId":"agent_123"}`, status: 400},
		{name: "missing number", body: `{"callId":"` + callID + `"}`, status: 400},
		{name: "numeric number", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":15551234567}`, status: 400},
		{name: "local number", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"5551234567"}`, status: 400},
		{name: "zero country code", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+0123456789"}`, status: 400},
		{name: "long number", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+1234567890123456"}`, status: 400},
		{name: "number suffix", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567\n"}`, status: 400},
		{name: "SIP address", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"sip:someone@example.com"}`, status: 400},
		{name: "missing provider", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","providerAgentId":"agent_123"}`, status: 400},
		{name: "blank provider", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","provider":" ","providerAgentId":"agent_123"}`, status: 400},
		{name: "unknown provider", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","provider":"unknown","providerAgentId":"agent_123"}`, status: 400},
		{name: "missing provider agent ID", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","provider":"cartesia"}`, status: 400},
		{name: "blank provider agent ID", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","provider":"cartesia","providerAgentId":" "}`, status: 400},
		{name: "unknown field", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567","extra":true}`, status: 400},
		{name: "trailing JSON", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567"} {}`, status: 400},
		{name: "trailing garbage", body: `{"callId":"` + callID + `","from":"+15550000000","carrier":"twilio","to":"+15551234567"} garbage`, status: 400},
		{name: "large body", body: `{"to":"` + strings.Repeat("1", 5000) + `"}`, status: 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			var called bool
			handler := NewHandler(t.Context(), "test-bridge-token", "cartesia", func(Request) {
				called = true
			})
			request := callRequest(test.body)
			if test.header != "" {
				request.Header.Set(test.header, test.value)
			}
			if test.method != "" {
				request.Method = test.method
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if called {
				t.Fatal("invalid request started a call")
			}
			if response.Code != test.status {
				t.Fatalf("expected %d, got %d: %s", test.status, response.Code, response.Body)
			}
			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Error.Code == "" || body.Error.Message == "" {
				t.Fatalf("expected an error envelope, got %s", response.Body)
			}
		})
	}
}

func TestHandlerRejectsCallsOnceTheBridgeIsStopping(t *testing.T) {
	running, stop := context.WithCancel(t.Context())
	stop()
	handler := NewHandler(running, "test-bridge-token", "cartesia", func(Request) {
		t.Error("a stopping bridge started a call")
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, callRequest(callBody))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", response.Code)
	}
}

func TestHandlerWithoutTokenFailsClosed(t *testing.T) {
	handler := NewHandler(t.Context(), "", "cartesia", func(Request) {
		t.Error("handler without a configured token started a call")
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, callRequest(callBody))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unexpected status %d", response.Code)
	}
}

// captureLogs collects the default logger's output for one test.
//
// Parameters:
//   - t: restores the earlier logger when the test ends
//
// Returns:
//   - the buffer that receives the log lines
func captureLogs(t *testing.T) *strings.Builder {
	t.Helper()
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

func TestHandlerLogsRejectedRequestWithoutTheNumber(t *testing.T) {
	logs := captureLogs(t)
	handler := NewHandler(t.Context(), "test-bridge-token", "cartesia", func(Request) {
		t.Error("a rejected request started a call")
	})
	request := callRequest(callBody)
	request.Header.Set("Authorization", "Bearer wrong")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", response.Code)
	}

	// Check that the log names the reason and the sender, but not the number
	line := logs.String()
	for _, want := range []string{"level=WARN", `msg="Request rejected"`, "path=/call", "status=401", "code=unauthorized", "remote=192.0.2.1"} {
		if !strings.Contains(line, want) {
			t.Fatalf("expected %q in the log line, got %q", want, line)
		}
	}
	if strings.Contains(line, "+15551234567") {
		t.Fatalf("the log line records the destination number: %q", line)
	}
}
