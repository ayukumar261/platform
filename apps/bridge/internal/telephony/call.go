package telephony

import (
	// Standard Library
	"context"
	"errors"
	"strings"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"
)

// Constants
const (
	RoomPrefix = "call"

	Inbound  Direction = "inbound"
	Outbound Direction = "outbound"
)

// Dial Errors
var (
	ErrBusy     = errors.New("busy")
	ErrNoAnswer = errors.New("no answer")
	ErrDeclined = errors.New("declined")
)

// Room Namespace
var roomNamespace = uuid.MustParse("cbcadc8e-429a-4ca1-bd3b-2b30cbc118e0")

type Service interface {
	Dial(ctx context.Context, request OutboundRequest) (Call, error)
	Attach(ctx context.Context, request InboundRequest) (Call, error)
}

type OutboundRequest struct {
	TrunkID  string
	From     string
	To       string
	RoomName string
}

type InboundRequest struct {
	From                string
	To                  string
	RoomName            string
	ParticipantIdentity string
}

type Call interface {
	Control
	Audio
	Info() Info
	Done() <-chan struct{}
	Err() error
}

type Control interface {
	SendDTMF(ctx context.Context, digits string) error
	End(ctx context.Context) error
}

type Audio interface {
	ReadAudio(ctx context.Context) ([]byte, error)
	WriteAudio(ctx context.Context, audio []byte) error
	ClearAudio(ctx context.Context) error
	DrainAudio(ctx context.Context) error
}

type Info struct {
	SIPCallID             string
	Direction             Direction
	From                  string
	To                    string
	RoomName              string
	ParticipantIdentities map[callsv1.ParticipantKind]string
}

type Direction string

// RoomName names the room for an outbound call the way LiveKit's inbound
// dispatch rule names a room for an inbound call: RoomPrefix, the participant's
// phone number, and a unique suffix, joined by "_". The suffix is the call ID,
// so that CallID can read it back.
//
// Parameters:
//   - phoneNumber: the participant's phone number
//   - callID: the UUID that the Express API gave the call
//
// Returns:
//   - the room's name
func RoomName(phoneNumber, callID string) string {
	return RoomPrefix + "_" + phoneNumber + "_" + callID
}

// CallID finds the platform call ID from a room's name, so every part of the
// bridge gets the same ID for a room.
//
// An outbound room's name ends with the ID that the Express API gave the call.
// An inbound room's name ends with LiveKit's own suffix instead, so its ID is a
// UUID made from the whole name, which keeps the phone number out of the ID.
//
// Parameters:
//   - roomName: the LiveKit room's name
//
// Returns:
//   - the call ID, or "" if the room does not carry a call
func CallID(roomName string) string {
	rest, ok := strings.CutPrefix(roomName, RoomPrefix+"_")
	if !ok || rest == "" {
		return ""
	}

	// Use an outbound call's own ID
	suffix := rest[strings.LastIndex(rest, "_")+1:]
	if uuid.Validate(suffix) == nil {
		return suffix
	}
	return uuid.NewSHA1(roomNamespace, []byte(roomName)).String()
}
