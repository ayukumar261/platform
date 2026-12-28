package telephony

import (
	// Standard Library
	"strings"
	"testing"

	// UUID
	"github.com/google/uuid"
)

// Constants
const (
	testCallID            = "7f89fb58-646e-44f1-b91c-a430c06bc912"
	testParticipantNumber = "+15551234567"
	testRoomName          = "call_" + testParticipantNumber + "_aB3xYz9QkLmN"
)

func TestRoomNameCarriesCallID(t *testing.T) {
	// Name the room for an outbound call
	name := RoomName(testParticipantNumber, testCallID)

	// Check the name has the number and call ID
	if expected := "call_" + testParticipantNumber + "_" + testCallID; name != expected {
		t.Errorf("expected room name %q, got %q", expected, name)
	}

	// Check the call ID can be read back
	if callID := CallID(name); callID != testCallID {
		t.Errorf("expected call ID %q, got %q", testCallID, callID)
	}
}

func TestCallIDHidesPhoneNumber(t *testing.T) {
	// Find the call ID for an inbound call
	callID := CallID(testRoomName)

	// Check the call ID is a UUID
	if err := uuid.Validate(callID); err != nil {
		t.Errorf("expected a UUID, got %q", callID)
	}

	// Check the call ID leaves out the number
	if strings.Contains(callID, "5551234567") {
		t.Errorf("expected a call ID without the number, got %q", callID)
	}
}

func TestCallIDIsDifferentForEachRoom(t *testing.T) {
	// Find the call ID for an inbound call
	callID := CallID(testRoomName)

	// Check the same room has the same call ID
	if again := CallID(testRoomName); again != callID {
		t.Errorf("expected call ID %q again, got %q", callID, again)
	}

	// Check another room has another call ID
	if other := CallID("call_" + testParticipantNumber + "_zZ9yY8xX7wW6"); other == callID {
		t.Errorf("expected another call ID, got %q for both rooms", callID)
	}
}

func TestCallIDIgnoresOtherRooms(t *testing.T) {
	// List rooms that do not carry a call
	for _, name := range []string{"meeting-123", "call_", "call-123"} {
		t.Run(name, func(t *testing.T) {
			// Check there is no call ID
			if callID := CallID(name); callID != "" {
				t.Errorf("expected no call ID, got %q", callID)
			}
		})
	}
}
