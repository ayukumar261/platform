package events

import (
	// Standard Library
	"testing"
	"time"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// NATS
	"github.com/nats-io/nats.go/jetstream"

	// Protobuf
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// agentSaid returns an event without an ID or a time.
//
// Returns:
//   - an agent_said event for call-42
func agentSaid() *callsv1.CallEvent {
	return &callsv1.CallEvent{
		CallId: "call-42",
		Event:  &callsv1.CallEvent_AgentSaid{AgentSaid: &callsv1.AgentSaid{Text: "Hello"}},
	}
}

func TestEncodeNamesSubjectAfterPayload(t *testing.T) {
	message, err := encode(agentSaid())
	if err != nil {
		t.Fatal(err)
	}

	if message.Subject != "calls.v1.agent_said" {
		t.Errorf("expected subject calls.v1.agent_said, got %s", message.Subject)
	}
	if stream := message.Header.Get(jetstream.ExpectedStreamHeader); stream != "CALL_EVENTS" {
		t.Errorf("expected stream CALL_EVENTS, got %q", stream)
	}
}

func TestEncodeFillsInIDAndTime(t *testing.T) {
	event := agentSaid()
	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	if event.Id == "" || message.Header.Get(jetstream.MsgIDHeader) != event.Id {
		t.Errorf("expected the message ID to be the new event ID, got %q and %q", message.Header.Get(jetstream.MsgIDHeader), event.Id)
	}
	if err := event.OccurredAt.CheckValid(); err != nil {
		t.Errorf("expected a valid time: %v", err)
	}
}

func TestEncodeReplacesGivenIDButKeepsGivenTime(t *testing.T) {
	occurredAt := timestamppb.New(time.Unix(1720000000, 0))
	event := agentSaid()
	event.Id = "EV_test"
	event.OccurredAt = occurredAt

	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	if event.Id == "EV_test" || message.Header.Get(jetstream.MsgIDHeader) != event.Id {
		t.Errorf("expected the message ID to be a new event ID, got %q and %q", message.Header.Get(jetstream.MsgIDHeader), event.Id)
	}
	if !proto.Equal(event.OccurredAt, occurredAt) {
		t.Errorf("expected time %v, got %v", occurredAt, event.OccurredAt)
	}
}

func TestEncodeWritesProtobuf(t *testing.T) {
	event := agentSaid()
	message, err := encode(event)
	if err != nil {
		t.Fatal(err)
	}

	var decoded callsv1.CallEvent
	if err := proto.Unmarshal(message.Data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(&decoded, event) {
		t.Errorf("expected %v, got %v", event, &decoded)
	}
}

func TestEncodeRejectsIncompleteEvents(t *testing.T) {
	for _, event := range []*callsv1.CallEvent{
		nil,
		{CallId: "call-42"},
		{Event: &callsv1.CallEvent_AgentEnded{AgentEnded: &callsv1.AgentEnded{}}},
	} {
		if _, err := encode(event); err == nil {
			t.Errorf("expected an error for %v", event)
		}
	}
}
