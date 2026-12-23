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
const callID = "7f89fb58-646e-44f1-b91c-a430c06bc912"

type fakeMessage struct {
	jetstream.Msg
	data     []byte
	ackError error
	steps    *[]string
}

// Data returns the message's bytes.
//
// Returns:
//   - the Protobuf bytes given to the test
func (m fakeMessage) Data() []byte { return m.data }

// DoubleAck records that the message was acknowledged.
//
// Returns:
//   - the error given to the test
func (m fakeMessage) DoubleAck(context.Context) error {
	*m.steps = append(*m.steps, "ack")
	return m.ackError
}

// Term records that the message was dropped.
//
// Returns:
//   - nil, always
func (m fakeMessage) Term() error {
	*m.steps = append(*m.steps, "drop")
	return nil
}

// callRequestMessage returns a request that can be dialed.
//
// Returns:
//   - a request with every field set
func callRequestMessage() *callsv1.CallRequest {
	return &callsv1.CallRequest{
		CallId:          callID,
		From:            "+15550000000",
		To:              "+15551234567",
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
//   - ackError: the error that acknowledging returns
//
// Returns:
//   - what happened to the message, in order
//   - the requests that were dialed
func handleRequest(ctx context.Context, t *testing.T, request *callsv1.CallRequest, ackError error) ([]string, []Request) {
	t.Helper()
	data, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	var steps []string
	var dialed []Request
	consumer := &Consumer{dial: func(request Request) {
		steps = append(steps, "dial")
		dialed = append(dialed, request)
	}}
	consumer.handle(ctx, fakeMessage{data: data, ackError: ackError, steps: &steps})
	return steps, dialed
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
	steps, dialed := handleRequest(t.Context(), t, callRequestMessage(), nil)

	if !slices.Equal(steps, []string{"ack", "dial"}) {
		t.Fatalf("expected an acknowledgement and then a dial, got %v", steps)
	}
	expected := Request{
		RoomName:        "call_+15551234567_" + callID,
		From:            "+15550000000",
		To:              "+15551234567",
		Carrier:         "twilio",
		Provider:        "cartesia",
		ProviderAgentID: "agent_123",
	}
	if dialed[0] != expected {
		t.Fatalf("expected %+v, got %+v", expected, dialed[0])
	}
}

func TestHandleDoesNotDialWithoutConfirmation(t *testing.T) {
	logs := captureLogs(t)
	steps, _ := handleRequest(t.Context(), t, callRequestMessage(), errors.New("timeout"))

	if !slices.Equal(steps, []string{"ack"}) {
		t.Fatalf("expected no dial, got %v", steps)
	}
	if !strings.Contains(logs.String(), "call_id="+callID) {
		t.Fatalf("expected the call ID in the log line, got %q", logs)
	}
}

func TestHandleLeavesRequestInQueueWhenStopping(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if steps, _ := handleRequest(ctx, t, callRequestMessage(), nil); len(steps) != 0 {
		t.Fatalf("expected the request to stay in the queue, got %v", steps)
	}
}

func TestHandleDropsInvalidRequests(t *testing.T) {
	for name, change := range map[string]func(*callsv1.CallRequest){
		"call ID":           func(r *callsv1.CallRequest) { r.CallId = "wrong" },
		"from number":       func(r *callsv1.CallRequest) { r.From = "" },
		"to number":         func(r *callsv1.CallRequest) { r.To = "5551234567" },
		"carrier":           func(r *callsv1.CallRequest) { r.Carrier = callsv1.Carrier_CARRIER_UNSPECIFIED },
		"provider":          func(r *callsv1.CallRequest) { r.Provider = callsv1.Provider_PROVIDER_UNSPECIFIED },
		"provider agent ID": func(r *callsv1.CallRequest) { r.ProviderAgentId = " " },
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			request := callRequestMessage()
			change(request)

			if steps, _ := handleRequest(t.Context(), t, request, nil); !slices.Equal(steps, []string{"drop"}) {
				t.Fatalf("expected the request to be dropped, got %v", steps)
			}
			if line := logs.String(); !strings.Contains(line, name) || strings.Contains(line, "555") {
				t.Fatalf("expected a log line that names the %s without a number, got %q", name, line)
			}
		})
	}
}

func TestParseRequestRejectsOtherBytes(t *testing.T) {
	if _, err := parseRequest([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected an error for bytes that are not a call request")
	}
}
