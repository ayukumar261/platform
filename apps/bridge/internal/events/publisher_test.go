package events

import (
	// Standard Library
	"slices"
	"testing"
	"time"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"

	// NATS
	"github.com/nats-io/nats.go/jetstream"

	// Protobuf
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Constants
const (
	testCallID  = "7f89fb58-646e-44f1-b91c-a430c06bc912"
	testEventID = "0b6f7c1e-2d3a-4b5c-8d9e-0f1a2b3c4d5e"
)

// newAgentSaidEvent returns an event without an ID or a time.
//
// Returns:
//   - an agent_said event that can be published
func newAgentSaidEvent() *callsv1.CallEvent {
	return &callsv1.CallEvent{
		CallId: testCallID,
		Event:  &callsv1.CallEvent_AgentSaid{AgentSaid: &callsv1.AgentSaid{Text: "Hello"}},
	}
}

func TestEncodeNamesSubjectAfterPayload(t *testing.T) {
	// Start with an event for what the agent said
	event := newAgentSaidEvent()

	// Encode the event
	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	// Check the subject
	if message.Subject != "calls.v1.agent_said" {
		t.Errorf("expected subject calls.v1.agent_said, got %s", message.Subject)
	}

	// Check the stream
	if name := message.Header.Get(jetstream.ExpectedStreamHeader); name != "CALL_EVENTS" {
		t.Errorf("expected stream CALL_EVENTS, got %q", name)
	}
}

func TestEncodeWritesProtobuf(t *testing.T) {
	// Start with an event for what the agent said
	event := newAgentSaidEvent()

	// Encode the event
	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	// Decode the message
	var decoded callsv1.CallEvent
	if err := proto.Unmarshal(message.Data, &decoded); err != nil {
		t.Fatal(err)
	}

	// Check the event is the same
	if !proto.Equal(&decoded, event) {
		t.Errorf("expected %v, got %v", event, &decoded)
	}
}

func TestEncodeFillsInIDAndTime(t *testing.T) {
	// Start with an event without an ID or a time
	event := newAgentSaidEvent()

	// Encode the event
	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	// Check the event has a new ID
	if err := uuid.Validate(event.Id); err != nil {
		t.Errorf("expected a UUID, got %q", event.Id)
	}

	// Check the message has the same ID
	if id := message.Header.Get(jetstream.MsgIDHeader); id != event.Id {
		t.Errorf("expected message ID %q, got %q", event.Id, id)
	}

	// Check the event has a time
	if err := event.OccurredAt.CheckValid(); err != nil {
		t.Errorf("expected a valid time: %v", err)
	}
}

func TestEncodeMakesIDsInOrder(t *testing.T) {
	// Encode many events
	var ids []string
	for range 1000 {
		event := newAgentSaidEvent()
		if _, err := encode(event); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, event.Id)
	}

	// Check the IDs are in order
	if !slices.IsSorted(ids) {
		t.Errorf("expected IDs in order, got %v", ids)
	}
}

func TestEncodeKeepsGivenIDAndTime(t *testing.T) {
	// Start with an event that has an ID and a time
	occurredAt := timestamppb.New(time.Unix(1720000000, 0))
	event := newAgentSaidEvent()
	event.Id = testEventID
	event.OccurredAt = occurredAt

	// Encode the event
	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	// Check the event has the same ID
	if event.Id != testEventID {
		t.Errorf("expected event ID %q, got %q", testEventID, event.Id)
	}

	// Check the message has the same ID
	if id := message.Header.Get(jetstream.MsgIDHeader); id != testEventID {
		t.Errorf("expected message ID %q, got %q", testEventID, id)
	}

	// Check the event has the same time
	if !proto.Equal(event.OccurredAt, occurredAt) {
		t.Errorf("expected time %v, got %v", occurredAt, event.OccurredAt)
	}
}

func TestEncodeRejectsInvalidEvents(t *testing.T) {
	// List the change that makes each event invalid
	for name, change := range map[string]func(*callsv1.CallEvent){
		"missing call ID":  func(e *callsv1.CallEvent) { e.CallId = "" },
		"missing payload":  func(e *callsv1.CallEvent) { e.Event = nil },
		"invalid event ID": func(e *callsv1.CallEvent) { e.Id = "EV_test" },
	} {
		t.Run(name, func(t *testing.T) {
			// Start with an invalid event
			event := newAgentSaidEvent()
			change(event)

			// Check the event is rejected
			if _, err := encode(event); err == nil {
				t.Errorf("expected an error for %v", event)
			}
		})
	}
}

func TestEncodeRejectsMissingEvent(t *testing.T) {
	// Encode without an event
	if _, err := encode(nil); err == nil {
		t.Error("expected an error for a missing event")
	}
}
