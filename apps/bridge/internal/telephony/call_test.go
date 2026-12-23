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
	roomName   = "call_+15551234567_aB3xYz9QkLmN"
	testCallID = "7f89fb58-646e-44f1-b91c-a430c06bc912"
)

func TestRoomNameCarriesCallID(t *testing.T) {
	name := RoomName("+15551234567", testCallID)
	if name != "call_+15551234567_"+testCallID {
		t.Errorf("expected a name shaped like %q, got %q", roomName, name)
	}
	if got := CallID(name); got != testCallID {
		t.Errorf("expected call ID %q, got %q", testCallID, got)
	}
}

func TestCallIDHidesPhoneNumber(t *testing.T) {
	callID := CallID(roomName)
	if _, err := uuid.Parse(callID); err != nil || strings.Contains(callID, "5551234567") {
		t.Fatalf("expected a UUID without the phone number, got %q", callID)
	}
	if again := CallID(roomName); again != callID {
		t.Errorf("expected the same call ID for the same room, got %q and %q", callID, again)
	}
	if other := CallID("call_+15551234567_zZ9yY8xX7wW6"); other == callID {
		t.Errorf("expected another room to get another call ID, got %q for both", callID)
	}
}

func TestCallIDIgnoresOtherRooms(t *testing.T) {
	for _, roomName := range []string{"meeting-123", "call_", "call-123"} {
		if got := CallID(roomName); got != "" {
			t.Errorf("expected no call ID for %q, got %q", roomName, got)
		}
	}
}
