package livekit

import (
	// Standard Library
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	// Internal
	"bridge/internal/events"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	// Twirp
	"github.com/twitchtv/twirp"
)

// Constants
const (
	keypad        = "0123456789*#ABCD"
	hangUpTimeout = 5 * time.Second
)

type transport interface {
	telephony.Audio
	SendDigit(code uint32, digit string) error
	WaitReady(ctx context.Context) error
	Done() <-chan struct{}
	Err() error
	Close()
}

type Service struct {
	sip   *lksdk.SIPClient
	rooms *lksdk.RoomServiceClient
	join  func(ctx context.Context, roomName string, identities map[callsv1.ParticipantKind]string) (transport, error)
}

// New creates a service without contacting the LiveKit server.
//
// Parameters:
//   - url: the LiveKit server URL
//   - apiKey: identifies the bridge to LiveKit
//   - apiSecret: signs the access tokens for each request and room
//   - publish: queues each digit that a participant presses
//
// Returns:
//   - a service that dials outbound calls and attaches to inbound calls
func New(url, apiKey, apiSecret string, publish events.Publish) *Service {
	return &Service{
		sip:   lksdk.NewSIPClient(url, apiKey, apiSecret),
		rooms: lksdk.NewRoomServiceClient(url, apiKey, apiSecret),
		join: func(ctx context.Context, roomName string, identities map[callsv1.ParticipantKind]string) (transport, error) {
			return joinRoom(ctx, url, apiKey, apiSecret, roomName, identities, publish)
		},
	}
}

// Dial calls request.To and returns once someone answers.
//
// The steps are:
//  1. Join the room, so that the agent hears the first word.
//  2. Dial through the trunk and wait for an answer.
//  3. Wait until the participant can hear the agent.
//
// If a step fails, Dial hangs up and leaves the room. The error includes
// telephony.ErrBusy, ErrNoAnswer, or ErrDeclined if that is why it failed.
//
// Parameters:
//   - ctx: stops dialing early if it is cancelled or times out
//   - request: the trunk, numbers, and room for the call
//
// Returns:
//   - the answered call
//   - an error if nobody answers or the audio cannot start
func (s *Service) Dial(ctx context.Context, request telephony.OutboundRequest) (telephony.Call, error) {
	participantIdentity := "participant-" + uuid.NewString()
	info := telephony.Info{
		Direction: telephony.Outbound,
		From:      request.From,
		To:        request.To,
		RoomName:  request.RoomName,
		ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   participantIdentity,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: "agent-" + uuid.NewString(),
		},
	}

	// Join the room, so that the agent hears the first word
	room, err := s.join(ctx, info.RoomName, info.ParticipantIdentities)
	if err != nil {
		return nil, err
	}
	c := &call{transport: room, info: info, rooms: s.rooms}

	// Dial through the trunk and wait for an answer
	participant, err := s.sip.CreateSIPParticipant(ctx, &livekit.CreateSIPParticipantRequest{
		SipTrunkId:          request.TrunkID,
		SipNumber:           request.From,
		SipCallTo:           request.To,
		RoomName:            info.RoomName,
		ParticipantIdentity: participantIdentity,
		WaitUntilAnswered:   true,
	})
	if err != nil {
		status := lksdk.SIPStatusFrom(err).GetCode()

		// Check for a busy line
		if status == livekit.SIPStatusCode_SIP_STATUS_BUSY_HERE || status == livekit.SIPStatusCode_SIP_STATUS_GLOBAL_BUSY_EVERYWHERE {
			err = fmt.Errorf("%w: %w", telephony.ErrBusy, err)
		}

		// Check for a call that nobody answered
		if status == livekit.SIPStatusCode_SIP_STATUS_REQUEST_TIMEOUT || status == livekit.SIPStatusCode_SIP_STATUS_TEMPORARILY_UNAVAILABLE || strings.Contains(err.Error(), "sip request timed out") {
			err = fmt.Errorf("%w: %w", telephony.ErrNoAnswer, err)
		}

		// Check for a declined call
		if status == livekit.SIPStatusCode_SIP_STATUS_GLOBAL_DECLINE {
			err = fmt.Errorf("%w: %w", telephony.ErrDeclined, err)
		}

		// Hang up, in case LiveKit placed the call before failing
		return nil, errors.Join(fmt.Errorf("dial: %w", err), c.End(context.WithoutCancel(ctx)))
	}
	c.info.SIPCallID = participant.SipCallId

	// Wait until the participant can hear the agent
	if err := room.WaitReady(ctx); err != nil {
		return nil, errors.Join(err, c.End(context.WithoutCancel(ctx)))
	}
	return c, nil
}

// Attach joins the room of a call that LiveKit has already answered.
//
// The steps are:
//  1. Find the participant to get the SIP call ID.
//  2. Join the room, so that the agent can talk to the caller.
//  3. Wait until the participant can hear the agent.
//
// If a step fails, Attach hangs up and leaves the room. It leaves a
// participant that is not a phone call alone.
//
// Parameters:
//   - ctx: stops attaching early if it is cancelled or times out
//   - request: the numbers, room, and participant for the call
//
// Returns:
//   - the call
//   - an error if the participant is not a phone call or the audio cannot start
func (s *Service) Attach(ctx context.Context, request telephony.InboundRequest) (telephony.Call, error) {
	participantIdentity := request.ParticipantIdentity
	info := telephony.Info{
		Direction: telephony.Inbound,
		From:      request.From,
		To:        request.To,
		RoomName:  request.RoomName,
		ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   participantIdentity,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: "agent-" + uuid.NewString(),
		},
	}

	// Find the participant to get the SIP call ID
	participant, err := s.rooms.GetParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     info.RoomName,
		Identity: participantIdentity,
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("get participant: %w", err), hangUp(context.WithoutCancel(ctx), s.rooms, info.RoomName, participantIdentity))
	}
	if participant.Kind != livekit.ParticipantInfo_SIP {
		return nil, fmt.Errorf("participant %q is not a phone call", participantIdentity)
	}
	info.SIPCallID = participant.Attributes[livekit.AttrSIPCallID]

	// Join the room, so that the agent can talk to the caller
	room, err := s.join(ctx, info.RoomName, info.ParticipantIdentities)
	if err != nil {
		return nil, errors.Join(err, hangUp(context.WithoutCancel(ctx), s.rooms, info.RoomName, participantIdentity))
	}
	c := &call{transport: room, info: info, rooms: s.rooms}

	// Wait until the participant can hear the agent
	if err := room.WaitReady(ctx); err != nil {
		return nil, errors.Join(err, c.End(context.WithoutCancel(ctx)))
	}
	return c, nil
}

type call struct {
	transport
	info  telephony.Info
	rooms *lksdk.RoomServiceClient
}

// Info describes the call.
//
// Returns:
//   - the SIP call ID, direction, numbers, room, and participants
func (c *call) Info() telephony.Info {
	return c.info
}

// SendDTMF sends digits to the participant, in order. It checks every digit
// first, so that a bad sequence sends nothing.
//
// Parameters:
//   - digits: the digits to send, from 0-9, *, #, and A-D
//
// Returns:
//   - nil when every digit was sent
//   - an error if a digit is invalid or cannot be sent
func (c *call) SendDTMF(_ context.Context, digits string) error {
	// Check every digit first, so that a bad sequence sends nothing
	for _, digit := range digits {
		if !strings.ContainsRune(keypad, digit) {
			return fmt.Errorf("%q is not a DTMF digit", digit)
		}
	}

	// Send each digit
	for _, digit := range digits {
		code := uint32(strings.IndexRune(keypad, digit))
		if err := c.SendDigit(code, string(digit)); err != nil {
			return fmt.Errorf("send DTMF: %w", err)
		}
	}
	return nil
}

// End hangs up by removing the participant from the room, then leaves the room.
//
// It is safe to call more than once, because a participant who already left
// counts as hung up.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//
// Returns:
//   - nil when the participant has left the room
//   - an error if LiveKit cannot be reached or rejects the request
func (c *call) End(ctx context.Context) error {
	err := hangUp(ctx, c.rooms, c.info.RoomName, c.info.ParticipantIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP])

	// Leave the room
	c.Close()

	return err
}

// hangUp ends a phone call by removing the participant from its room. A
// participant who already left counts as hung up.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - rooms: the client that removes participants
//   - roomName: the room that carries the call
//   - identity: the participant to remove
//
// Returns:
//   - nil when the participant has left the room
//   - an error if LiveKit cannot be reached or rejects the request
func hangUp(ctx context.Context, rooms *lksdk.RoomServiceClient, roomName, identity string) error {
	// Remove the participant, which hangs up the call
	ctx, cancel := context.WithTimeout(ctx, hangUpTimeout)
	defer cancel()
	_, err := rooms.RemoveParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     roomName,
		Identity: identity,
	})
	var twirpErr twirp.Error
	if errors.As(err, &twirpErr) && twirpErr.Code() == twirp.NotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("remove participant: %w", err)
	}
	return nil
}
