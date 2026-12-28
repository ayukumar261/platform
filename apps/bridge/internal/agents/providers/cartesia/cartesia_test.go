package cartesia

import (
	// Standard Library
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	// Internal
	"bridge/internal/agents"

	// Gorilla WebSocket
	"github.com/gorilla/websocket"
)

// Constants
const (
	testAPIKey = "test-api-key"
	testCallID = "call-test"
)

// Session Configuration
var testConfig = agents.SessionConfig{
	AgentID: "agent-test",
	Audio:   agents.AudioFormat{Encoding: agents.PCM16LE, SampleRate: 16000, Channels: 1},
}

// newTestProvider points a provider at a local server.
//
// Parameters:
//   - t: closes the server when the test ends
//   - handler: answers each connection in place of Cartesia
//
// Returns:
//   - a provider that never contacts Cartesia
func newTestProvider(t *testing.T, handler http.HandlerFunc) *Provider {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	provider := New(testAPIKey)
	provider.endpoint = strings.Replace(server.URL, "http://", "ws://", 1) + "/"
	return provider
}

// startCartesia accepts each session like Cartesia does, then runs talk.
//
// Parameters:
//   - t: closes the server when the test ends
//   - talk: plays Cartesia's side of the session, which disconnects when it returns
//
// Returns:
//   - a provider that connects to the local server
func startCartesia(t *testing.T, talk func(conn *websocket.Conn)) *Provider {
	t.Helper()
	return newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		// Accept the connection
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		// Answer session_create with session_ready
		readMessage(conn)
		conn.WriteJSON(map[string]any{"type": "session_ready", "call_id": testCallID})

		talk(conn)
	})
}

// readMessage waits up to a second for the bridge's next message.
//
// Parameters:
//   - conn: Cartesia's side of the connection
//
// Returns:
//   - the message, or nil if none arrives
func readMessage(conn *websocket.Conn) map[string]any {
	var message map[string]any
	conn.SetReadDeadline(time.Now().Add(time.Second))
	conn.ReadJSON(&message)
	return message
}

// closeWith closes the connection from Cartesia's side.
//
// Parameters:
//   - conn: Cartesia's side of the connection
//   - code: the WebSocket close code to send
func closeWith(conn *websocket.Conn, code int) {
	message := websocket.FormatCloseMessage(code, "")
	conn.WriteControl(websocket.CloseMessage, message, time.Now().Add(time.Second))
}

// startSession returns a session that has started.
//
// Parameters:
//   - t: closes the session when the test ends
//   - provider: creates the session with testConfig
//
// Returns:
//   - the started session
func startSession(t *testing.T, provider *Provider) agents.Session {
	t.Helper()
	session, err := provider.NewSession(t.Context(), testConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close(context.Background()) })

	if err := session.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return session
}

// expectEvents fails the test unless the session delivers only the expected
// events, in order, and then ends.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - session: the session to read from
//   - expected: the events that the session should deliver, or none
func expectEvents(t *testing.T, session agents.Session, expected ...agents.Event) {
	t.Helper()

	// Read events until the session ends
	var events []agents.Event
	for event := range session.Events() {
		events = append(events, event)
	}
	if !reflect.DeepEqual(events, expected) {
		t.Errorf("expected events %+v, got %+v", expected, events)
	}
}

func TestNewSessionRejectsUnsupportedAudio(t *testing.T) {
	// Start with stereo audio
	config := testConfig
	config.Audio.Channels = 2

	// Check the audio is rejected
	if _, err := New(testAPIKey).NewSession(t.Context(), config); err == nil {
		t.Error("expected an error for stereo audio")
	}
}

func TestStartSendsCredentialsAndAudioFormat(t *testing.T) {
	// Start a server that keeps what it receives
	var request *http.Request
	var create map[string]any
	provider := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		request = r
		create = readMessage(conn)
		conn.WriteJSON(map[string]any{"type": "session_ready"})
	})

	// Start the session
	startSession(t, provider)

	// Check the agent and version
	if url := request.URL.String(); url != "/agent-test?cartesia_version="+apiVersion {
		t.Errorf("expected the agent and version, got %s", url)
	}

	// Check the API key
	if key := request.Header.Get("X-API-Key"); key != testAPIKey {
		t.Errorf("expected API key %q, got %q", testAPIKey, key)
	}

	// Check the audio format
	expected := map[string]any{"type": "session_create", "audio": map[string]any{"input_format": "pcm_16000"}}
	if !reflect.DeepEqual(create, expected) {
		t.Errorf("expected %v, got %v", expected, create)
	}
}

func TestStartReportsRejectedConnection(t *testing.T) {
	// Start a server that rejects the API key
	provider := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	// Start the session
	session, err := provider.NewSession(t.Context(), testConfig)
	if err != nil {
		t.Fatal(err)
	}
	err = session.Start(t.Context())

	// Check the error says why
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("expected a 401 error, got %v", err)
	}

	// Check the session can still be closed
	if err := session.Close(t.Context()); err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestIDIsCartesiaCallID(t *testing.T) {
	// Start a session
	provider := startCartesia(t, func(*websocket.Conn) {})
	session := startSession(t, provider)

	// Check the ID is from Cartesia
	if id := session.ID(); id != testCallID {
		t.Errorf("expected ID %q, got %q", testCallID, id)
	}
}

func TestSendAudioSendsAudioInput(t *testing.T) {
	// Start a session that keeps the next message
	received := make(chan map[string]any, 1)
	provider := startCartesia(t, func(conn *websocket.Conn) {
		received <- readMessage(conn)
	})
	session := startSession(t, provider)

	// Send the participant's audio
	audio := []byte{1, 2, 3, 4}
	if err := session.SendAudio(t.Context(), audio); err != nil {
		t.Fatal(err)
	}

	// Check Cartesia received the audio
	expected := map[string]any{"type": "audio_input", "audio": base64.StdEncoding.EncodeToString(audio)}
	if message := <-received; !reflect.DeepEqual(message, expected) {
		t.Errorf("expected %v, got %v", expected, message)
	}
}

func TestEventsTranslateMessages(t *testing.T) {
	// Send one of each message
	provider := startCartesia(t, func(conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "audio_output", "audio": []byte{1, 2}})
		conn.WriteJSON(map[string]any{"type": "audio_output_clear"})
		conn.WriteJSON(map[string]any{"type": "dtmf_output", "digit": "#"})
		conn.WriteJSON(map[string]any{"type": "turn_ended", "role": "user", "text": "Hello"})
		closeWith(conn, websocket.CloseNormalClosure)
	})
	session := startSession(t, provider)

	// Check each message became an event
	expectEvents(t, session,
		agents.Event{Type: agents.AudioOutput, Audio: []byte{1, 2}},
		agents.Event{Type: agents.ClearAudio},
		agents.Event{Type: agents.SendDTMF, Digits: "#"},
		agents.Event{Type: agents.Transcript, Role: agents.User, Text: "Hello"},
	)

	// Check the session did not fail
	if err := session.Err(); err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestEventsKeepWordsOfTurnCutOffByHangUp(t *testing.T) {
	// Hang up while the agent is speaking
	provider := startCartesia(t, func(conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "turn_output_text_delta", "role": "assistant", "text": "Hi"})
		conn.WriteJSON(map[string]any{"type": "turn_output_text_delta", "role": "assistant", "text": " there."})
		conn.WriteJSON(map[string]any{"type": "turn_ended", "role": "assistant", "text": "Hi there."})
		conn.WriteJSON(map[string]any{"type": "turn_output_text_delta", "role": "assistant", "text": "Thanks,"})
		conn.WriteJSON(map[string]any{"type": "turn_ended", "role": "user", "text": "Okay"})
		conn.WriteJSON(map[string]any{"type": "turn_output_text_delta", "role": "assistant", "text": " goodbye."})
		closeWith(conn, websocket.CloseNormalClosure)
	})
	session := startSession(t, provider)

	// Check the last words were kept
	expectEvents(t, session,
		agents.Event{Type: agents.Transcript, Role: agents.Assistant, Text: "Hi there."},
		agents.Event{Type: agents.Transcript, Role: agents.User, Text: "Okay"},
		agents.Event{Type: agents.Transcript, Role: agents.Assistant, Text: "Thanks, goodbye."},
	)

	// Check the session did not fail
	if err := session.Err(); err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestEventsSkipNonFatalErrors(t *testing.T) {
	// Send an error that is not fatal
	provider := startCartesia(t, func(conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "error", "code": "invalid_event", "fatal": false})
		closeWith(conn, websocket.CloseNormalClosure)
	})
	session := startSession(t, provider)

	// Check there were no events
	expectEvents(t, session)

	// Check the session did not fail
	if err := session.Err(); err != nil {
		t.Errorf("expected no error, got %v", err)
	}
}

func TestEventsReportFatalError(t *testing.T) {
	// Send a fatal error
	provider := startCartesia(t, func(conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "error", "code": "agent_failed", "message": "agent unavailable", "fatal": true})
	})
	session := startSession(t, provider)

	// Check there were no events
	expectEvents(t, session)

	// Check the error has the message and code
	err := session.Err()
	if err == nil || !strings.Contains(err.Error(), "agent unavailable") || !strings.Contains(err.Error(), "agent_failed") {
		t.Errorf("expected an error with the message and code, got %v", err)
	}
}

func TestEventsReportAbnormalClose(t *testing.T) {
	// Close the connection with an error
	provider := startCartesia(t, func(conn *websocket.Conn) {
		closeWith(conn, websocket.CloseInternalServerErr)
	})
	session := startSession(t, provider)

	// Check there were no events
	expectEvents(t, session)

	// Check the session failed
	if session.Err() == nil {
		t.Error("expected the session to fail")
	}
}

func TestClientToolCallGetsErrorResult(t *testing.T) {
	// Call a client tool and keep the result
	received := make(chan map[string]any, 1)
	provider := startCartesia(t, func(conn *websocket.Conn) {
		conn.WriteJSON(map[string]any{"type": "client_tool_call", "tool_call_id": "tool-1", "expects_response": true})
		received <- readMessage(conn)
	})
	startSession(t, provider)

	// Check Cartesia received an error
	expected := map[string]any{
		"type":         "client_tool_result",
		"tool_call_id": "tool-1",
		"result":       "The bridge does not support client tools",
		"is_error":     true,
	}
	if message := <-received; !reflect.DeepEqual(message, expected) {
		t.Errorf("expected %v, got %v", expected, message)
	}
}

func TestCloseEndsSession(t *testing.T) {
	// Start a session that stays connected
	provider := startCartesia(t, func(conn *websocket.Conn) {
		// Wait until the bridge disconnects
		conn.SetReadDeadline(time.Time{})
		conn.ReadMessage()
	})
	session := startSession(t, provider)

	// Close the session twice
	for range 2 {
		if err := session.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	// Check there were no events
	expectEvents(t, session)
}
