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
	join  func(ctx context.Context, roomName, phoneIdentity string) (transport, error)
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
		join: func(ctx context.Context, roomName, phoneIdentity string) (transport, error) {
			return joinRoom(ctx, url, apiKey, apiSecret, roomName, phoneIdentity, publish)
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
	info := telephony.Info{
		Direction:           telephony.Outbound,
		From:                request.From,
		To:                  request.To,
		RoomName:            request.RoomName,
		ParticipantIdentity: "phone-" + uuid.NewString(),
	}

	// Join the room, so that the agent hears the first word
	media, err := s.join(ctx, info.RoomName, info.ParticipantIdentity)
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
		ParticipantIdentity: info.ParticipantIdentity,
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
// If the audio cannot start, AttachInbound hangs up on the caller and leaves
// the room, so that nobody waits in silence on a call that has no agent.
//
// Parameters:
//   - ctx: stops attaching early if it is cancelled or times out
//   - request: the room and the phone participant that the dispatch rule created
//
// Returns:
//   - the call
//   - an error if the participant is not a phone or the audio cannot start
func (s *Service) AttachInbound(ctx context.Context, request telephony.InboundRequest) (telephony.Call, error) {
	// Find the phone participant, which holds the call's numbers
	participant, err := s.rooms.GetParticipant(ctx, &livekit.RoomParticipantIdentity{
		Room:     request.RoomName,
		Identity: request.ParticipantIdentity,
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("get phone participant: %w", err), s.hangUp(ctx, request))
	}
	if participant.Kind != livekit.ParticipantInfo_SIP {
		return nil, fmt.Errorf("participant %q is not a phone call", request.ParticipantIdentity)
	}

	// Join the room and wait until the caller can hear the agent
	media, err := s.join(ctx, request.RoomName, request.ParticipantIdentity)
	if err != nil {
		return nil, errors.Join(err, s.hangUp(ctx, request))
	}
	if err := media.WaitReady(ctx); err != nil {
		media.Close()
		return nil, errors.Join(err, s.hangUp(ctx, request))
	}

	info := telephony.Info{
		ID:                  participant.Attributes[livekit.AttrSIPCallID],
		Direction:           telephony.Inbound,
		From:                participant.Attributes[livekit.AttrSIPPhoneNumber],
		To:                  participant.Attributes[livekit.AttrSIPTrunkNumber],
		RoomName:            request.RoomName,
		ParticipantIdentity: request.ParticipantIdentity,
	}
	return &call{transport: media, info: info, rooms: s.rooms}, nil
}

// hangUp removes the phone participant of a call that this attempt cannot
// answer, so that the caller is not left in silence. A phone that already
// left counts as hung up.
//
// Parameters:
//   - ctx: the context of the attempt that failed, which can be expired
//   - request: the room and the phone participant to remove
//
// Returns:
//   - nil when the phone has left the room
//   - an error if LiveKit cannot be reached or rejects the request
func (s *Service) hangUp(ctx context.Context, request telephony.InboundRequest) error {
	// Remove the phone even when the failed attempt has run out of time
	return removePhone(context.WithoutCancel(ctx), s.rooms, request.RoomName, request.ParticipantIdentity)
}

type call struct {
	transport
	info  telephony.Info
	rooms *lksdk.RoomServiceClient
}

// Info describes the call.
//
// Returns:
//   - the call's ID, direction, numbers, room, and phone participant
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
	err := removePhone(ctx, c.rooms, c.info.RoomName, c.info.ParticipantIdentity)

	// Leave the room
	c.Close()

	return err
}

// removePhone removes a phone participant, which hangs up its call. A phone
// that already left counts as hung up.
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
func removePhone(ctx context.Context, rooms *lksdk.RoomServiceClient, roomName, identity string) error {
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
