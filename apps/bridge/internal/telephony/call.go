package telephony

import (
	// Standard Library
	"context"
	"strings"

	// UUID
	"github.com/google/uuid"

	// LiveKit
	"github.com/livekit/protocol/utils/guid"
)

// Constants
const (
	RoomPrefix          = "call"
	AgentIdentityPrefix = "agent-"

	Inbound  Direction = "inbound"
	Outbound Direction = "outbound"
)

// Room Namespace
var roomNamespace = uuid.MustParse("cbcadc8e-429a-4ca1-bd3b-2b30cbc118e0")

type Service interface {
	DialOutbound(ctx context.Context, request OutboundRequest) (Call, error)
	AttachInbound(ctx context.Context, request InboundRequest) (Call, error)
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
	ID                  string
	Direction           Direction
	From                string
	To                  string
	RoomName            string
	ParticipantIdentity string
}

type Direction string

// RoomName names a new room for an outbound call the way LiveKit's inbound
// dispatch rule names a room for an inbound call: RoomPrefix, the number of the
// phone on the other end, and a random suffix, joined by "_".
//
// Parameters:
//   - phoneNumber: the number of the phone on the other end of the call
//
// Returns:
//   - the room's name, which is new on every call
func RoomName(phoneNumber string) string {
	return RoomPrefix + "_" + phoneNumber + "_" + guid.New("")
}

// CallID makes the platform call ID from a room's name. It is a UUID made from
// the whole name, so every part of the bridge gets the same ID for a room, and
// the phone number in the name stays out of the ID.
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
	return uuid.NewSHA1(roomNamespace, []byte(roomName)).String()
}
