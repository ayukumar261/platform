package outbound

import (
	// Standard Library
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	// Call Requests
	callsv1 "proto/gen/go/calls/v1"

	// NATS
	"github.com/nats-io/nats.go/jetstream"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// Constants
const (
	testCallID            = "7f89fb58-646e-44f1-b91c-a430c06bc912"
	testParticipantNumber = "+15551234567"
)

type fakeRecorder struct {
	steps     []string
	dialed    Request
	published *callsv1.CallEvent
}

// record adds one step to the list of what happened.
//
// Parameters:
//   - step: what happened, in a few words
func (r *fakeRecorder) record(step string) {
	r.steps = append(r.steps, step)
}

// dial records the call that the consumer dialed.
//
// Parameters:
//   - request: the call to record
func (r *fakeRecorder) dial(request Request) {
	r.record("call dialed")
	r.dialed = request
}

// publish records the event that the consumer published.
//
// Parameters:
//   - event: the event to record
func (r *fakeRecorder) publish(event *callsv1.CallEvent) {
	r.record("event published")
	r.published = event
}

type fakeMessage struct {
	jetstream.Msg
	recorder *fakeRecorder
	data     []byte
	ackErr   error
}

// Data returns the message's bytes.
//
// Returns:
//   - the Protobuf bytes that the test sets
func (m *fakeMessage) Data() []byte { return m.data }

// DoubleAck records that the request was acknowledged.
//
// Returns:
//   - ackErr, which is nil unless the test sets it
func (m *fakeMessage) DoubleAck(context.Context) error {
	m.recorder.record("request acknowledged")
	return m.ackErr
}

// Term records that the request was dropped.
//
// Returns:
//   - nil, always
func (m *fakeMessage) Term() error {
	m.recorder.record("request dropped")
	return nil
}

// newCallRequest returns a request that can be dialed.
//
// Returns:
//   - a request with every field set
func newCallRequest() *callsv1.CallRequest {
	return &callsv1.CallRequest{
		CallId:          testCallID,
		From:            PhoneNumber,
		To:              testParticipantNumber,
		Carrier:         callsv1.Carrier_CARRIER_TWILIO,
		Provider:        callsv1.Provider_PROVIDER_CARTESIA,
		ProviderAgentId: "agent_123",
	}
}

// handleRequest handles one message that holds request.
//
// Parameters:
//   - ctx: the context that handle runs with
//   - t: fails the test if the request cannot be encoded
//   - request: the request inside the message
//   - ackErr: the error that acknowledging returns
//
// Returns:
//   - the recorder that lists what the consumer did, in order
func handleRequest(ctx context.Context, t *testing.T, request *callsv1.CallRequest, ackErr error) *fakeRecorder {
	t.Helper()
	data, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	recorder := &fakeRecorder{}
	consumer := &Consumer{dial: recorder.dial, publish: recorder.publish}
	consumer.handle(ctx, &fakeMessage{recorder: recorder, data: data, ackErr: ackErr})
	return recorder
}

// expectSteps fails the test unless only the expected steps happened, in order.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - recorder: lists what happened
//   - expected: what should have happened
func expectSteps(t *testing.T, recorder *fakeRecorder, expected ...string) {
	t.Helper()
	if !slices.Equal(recorder.steps, expected) {
		t.Errorf("expected steps %q, got %q", expected, recorder.steps)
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

func TestHandleAcknowledgesBeforeDialing(t *testing.T) {
	// Start with a valid request
	request := newCallRequest()

	// Handle the request
	recorder := handleRequest(t.Context(), t, request, nil)

	// Check what happened
	expectSteps(t, recorder, "request acknowledged", "call dialed")

	// Check the right call was dialed
	expected := Request{
		RoomName:        "call_" + testParticipantNumber + "_" + testCallID,
		From:            PhoneNumber,
		To:              testParticipantNumber,
		Carrier:         "twilio",
		Provider:        "cartesia",
		ProviderAgentID: "agent_123",
	}
	if recorder.dialed != expected {
		t.Errorf("expected %+v, got %+v", expected, recorder.dialed)
	}
}

func TestHandleDoesNotDialWithoutConfirmation(t *testing.T) {
	// Start with a request that NATS cannot confirm
	request := newCallRequest()
	ackErr := errors.New("timeout")

	// Handle the request
	logs := captureLogs(t)
	recorder := handleRequest(t.Context(), t, request, ackErr)

	// Check what happened
	expectSteps(t, recorder, "request acknowledged")

	// Check the log line has the call ID
	if !strings.Contains(logs.String(), "call_id="+testCallID) {
		t.Errorf("expected the call ID in the log line, got %q", logs)
	}
}

func TestHandleLeavesRequestInQueueWhenStopping(t *testing.T) {
	// Start with a bridge that is stopping
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Handle the request
	recorder := handleRequest(ctx, t, newCallRequest(), nil)

	// Check nothing happened
	expectSteps(t, recorder)
}

func TestHandleEndsAndDropsInvalidRequests(t *testing.T) {
	// List the change that makes each request invalid
	for name, change := range map[string]func(*callsv1.CallRequest){
		"from number":       func(r *callsv1.CallRequest) { r.From = "" },
		"to number":         func(r *callsv1.CallRequest) { r.To = "5551234567" },
		"carrier":           func(r *callsv1.CallRequest) { r.Carrier = callsv1.Carrier_CARRIER_UNSPECIFIED },
		"provider":          func(r *callsv1.CallRequest) { r.Provider = callsv1.Provider_PROVIDER_UNSPECIFIED },
		"provider agent ID": func(r *callsv1.CallRequest) { r.ProviderAgentId = " " },
	} {
		t.Run(name, func(t *testing.T) {
			// Start with an invalid request
			request := newCallRequest()
			change(request)

			// Handle the request
			recorder := handleRequest(t.Context(), t, request, nil)

			// Check what happened
			expectSteps(t, recorder, "event published", "request dropped")

			// Check the platform ended the call
			event := recorder.published
			if event.GetCallId() != testCallID || event.GetCallEnded().GetEndedBy() != callsv1.EndedBy_ENDED_BY_PLATFORM {
				t.Errorf("expected the platform to end the call, got %v", event)
			}
		})
	}
}

func TestHandleDropsRequestWithInvalidCallID(t *testing.T) {
	// Start with an invalid call ID
	request := newCallRequest()
	request.CallId = "wrong"

	// Handle the request
	recorder := handleRequest(t.Context(), t, request, nil)

	// Check what happened
	expectSteps(t, recorder, "request dropped")
}

func TestParseRequestNamesInvalidFieldWithoutNumber(t *testing.T) {
	// Start with an invalid number
	request := newCallRequest()
	request.To = "5551234567"
	data, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	// Parse the request
	_, _, err = parseRequest(data)

	// Check the error names the field
	if err == nil || !strings.Contains(err.Error(), "to number") {
		t.Fatalf("expected an error that names the to number, got %v", err)
	}

	// Check the error leaves out the number
	if strings.Contains(err.Error(), "555") {
		t.Fatalf("expected an error without the number, got %v", err)
	}
}

func TestParseRequestRejectsOtherBytes(t *testing.T) {
	// Parse bytes from something else
	if _, _, err := parseRequest([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected an error for bytes that are not a call request")
	}
}
