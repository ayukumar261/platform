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
//   - publish: queues each digit that a phone presses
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

// DialOutbound calls request.To and returns once someone answers.
//
// The steps are:
//  1. Join the room, so that the agent hears the first word.
//  2. Dial through the trunk and wait for an answer.
//  3. Wait until the phone can hear the agent.
//
// If a step fails, DialOutbound hangs up and leaves the room.
//
// Parameters:
//   - ctx: stops dialing early if it is cancelled or times out
//   - request: the trunk, numbers, and room for the call
//
// Returns:
//   - the answered call
//   - an error if nobody answers or the audio cannot start
func (s *Service) DialOutbound(ctx context.Context, request telephony.OutboundRequest) (telephony.Call, error) {
	phoneIdentity := "phone-" + uuid.NewString()
	info := telephony.Info{
		Direction: telephony.Outbound,
		From:      request.From,
		To:        request.To,
		RoomName:  request.RoomName,
		ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   phoneIdentity,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: "agent-" + uuid.NewString(),
		},
	}

	// Join the room, so that the agent hears the first word
	media, err := s.join(ctx, info.RoomName, info.ParticipantIdentities)
	if err != nil {
		return nil, err
	}
	c := &call{transport: media, info: info, rooms: s.rooms}

	// Dial through the trunk and wait for an answer
	participant, err := s.sip.CreateSIPParticipant(ctx, &livekit.CreateSIPParticipantRequest{
		SipTrunkId:          request.TrunkID,
		SipNumber:           request.From,
		SipCallTo:           request.To,
		RoomName:            info.RoomName,
		ParticipantIdentity: phoneIdentity,
		WaitUntilAnswered:   true,
	})
	if err != nil {
		// Hang up, in case LiveKit placed the call before failing
		return nil, errors.Join(fmt.Errorf("dial: %w", err), c.End(context.WithoutCancel(ctx)))
	}
	c.info.ID = participant.SipCallId

	// Wait until the phone can hear the agent
	if err := media.WaitReady(ctx); err != nil {
		return nil, errors.Join(err, c.End(context.WithoutCancel(ctx)))
	}
	return c, nil
}

// AttachInbound joins the room of a call that LiveKit has already answered.
//
// The steps are:
//  1. Find the phone participant, which holds the call's ID.
//  2. Join the room, so that the agent can talk to the caller.
//  3. Wait until the phone can hear the agent.
//
// If a step fails, AttachInbound hangs up and leaves the room. It leaves a
// participant that is not a phone alone.
//
// Parameters:
//   - ctx: stops attaching early if it is cancelled or times out
//   - request: the numbers, room, and phone participant for the call
//
// Returns:
//   - the call
//   - an error if the participant is not a phone or the audio cannot start
func (s *Service) AttachInbound(ctx context.Context, request telephony.InboundRequest) (telephony.Call, error) {
	phoneIdentity := request.ParticipantIdentity
	info := telephony.Info{
		Direction: telephony.Inbound,
		From:      request.From,
		To:        request.To,
		RoomName:  request.RoomName,
		ParticipantIdentities: map[callsv1.ParticipantKind]string{
			callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   phoneIdentity,
			callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: "agent-" + uuid.NewString(),
		},
	}

	// Find the phone participant, which holds the call's ID
	participant, err := s.rooms.GetParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     info.RoomName,
		Identity: phoneIdentity,
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("get phone participant: %w", err), hangUp(context.WithoutCancel(ctx), s.rooms, info.RoomName, phoneIdentity))
	}
	if participant.Kind != livekit.ParticipantInfo_SIP {
		return nil, fmt.Errorf("participant %q is not a phone call", phoneIdentity)
	}
	info.ID = participant.Attributes[livekit.AttrSIPCallID]

	// Join the room, so that the agent can talk to the caller
	media, err := s.join(ctx, info.RoomName, info.ParticipantIdentities)
	if err != nil {
		return nil, errors.Join(err, hangUp(context.WithoutCancel(ctx), s.rooms, info.RoomName, phoneIdentity))
	}
	c := &call{transport: media, info: info, rooms: s.rooms}

	// Wait until the phone can hear the agent
	if err := media.WaitReady(ctx); err != nil {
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
//   - the call's ID, direction, numbers, room, and participants
func (c *call) Info() telephony.Info {
	return c.info
}

// SendDTMF sends digits to the phone, in order. It checks every digit first,
// so that a bad sequence sends nothing.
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

// End hangs up by removing the phone from the room, then leaves the room.
//
// It is safe to call more than once, because a phone that already left counts
// as hung up.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//
// Returns:
//   - nil when the phone has left the room
//   - an error if LiveKit cannot be reached or rejects the request
func (c *call) End(ctx context.Context) error {
	err := hangUp(ctx, c.rooms, c.info.RoomName, c.info.ParticipantIdentities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP])

	// Leave the room
	c.Close()

	return err
}

// hangUp ends a phone call by removing the phone from its room. A phone that
// already left counts as hung up.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - rooms: the client that removes participants
//   - roomName: the room that carries the call
//   - identity: the phone participant to remove
//
// Returns:
//   - nil when the phone has left the room
//   - an error if LiveKit cannot be reached or rejects the request
func hangUp(ctx context.Context, rooms *lksdk.RoomServiceClient, roomName, identity string) error {
	// Remove the phone, which hangs up the call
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
		return fmt.Errorf("remove phone participant: %w", err)
	}
	return nil
}
