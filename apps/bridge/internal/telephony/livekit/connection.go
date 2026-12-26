package livekit

import (
	// Standard Library
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	// Internal
	"bridge/internal/events"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// LiveKit
	"github.com/livekit/media-sdk"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/logger"
	lksdk "github.com/livekit/server-sdk-go/v2"
	lkmedia "github.com/livekit/server-sdk-go/v2/pkg/media"

	// Pion
	"github.com/pion/webrtc/v4"
)

// Constants
const (
	sampleRate = 16000
	channels   = 1
)

type connection struct {
	room   *lksdk.Room
	output *lkmedia.PCMLocalTrack
	input  audioInput

	ready     chan struct{}
	readyOnce sync.Once
	done      chan struct{}
	doneOnce  sync.Once
	err       error
}

// joinRoom connects the agent to a call's room and publishes its audio.
//
// Audio only flows between the agent and the participant, so the room should
// hold just this one call.
//
// Parameters:
//   - ctx: stops joining early if it is cancelled or times out
//   - url: the LiveKit server
//   - apiKey: the LiveKit API key
//   - apiSecret: the LiveKit API secret
//   - roomName: the room that carries the call
//   - identities: the agent to join as, and the participant, who may join later
//   - publish: queues each digit that the participant presses
//
// Returns:
//   - the connection; WaitReady reports when the participant can hear the agent
//   - an error if the agent cannot join the room or publish its audio
func joinRoom(ctx context.Context, url, apiKey, apiSecret, roomName string, identities map[callsv1.ParticipantKind]string, publish events.Publish) (transport, error) {
	participantIdentity := identities[callsv1.ParticipantKind_PARTICIPANT_KIND_SIP]
	agentIdentity := identities[callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT]

	// Create the agent's audio track
	output, err := lkmedia.NewPCMLocalTrack(sampleRate, channels, logger.GetLogger())
	if err != nil {
		return nil, fmt.Errorf("create agent track: %w", err)
	}

	c := &connection{
		output: output,
		input:  make(audioInput, 10),
		ready:  make(chan struct{}),
		done:   make(chan struct{}),
	}

	// Listen for room events
	callback := lksdk.NewRoomCallback()

	// Listen for the participant's audio
	callback.OnTrackSubscribed = func(track *webrtc.TrackRemote, _ *lksdk.RemoteTrackPublication, publisher *lksdk.RemoteParticipant) {
		// Skip other tracks
		if publisher.Identity() != participantIdentity || track.Kind() != webrtc.RTPCodecTypeAudio {
			return
		}

		// Decode the participant's audio
		_, err := lkmedia.NewPCMRemoteTrack(track, c.input, lkmedia.WithTargetSampleRate(sampleRate))
		if err != nil {
			c.finish(fmt.Errorf("decode participant audio: %w", err))
		}
	}

	// Watch for the participant's key presses
	callback.OnDataPacket = func(packet lksdk.DataPacket, params lksdk.DataReceiveParams) {
		// Skip other packets
		dtmf, ok := packet.(*livekit.SipDTMF)
		if !ok || params.SenderIdentity != participantIdentity {
			return
		}

		// Publish the key press
		publish(&callsv1.CallEvent{
			CallId: telephony.CallID(roomName),
			Event:  &callsv1.CallEvent_DtmfReceived{DtmfReceived: &callsv1.DtmfReceived{Digits: dtmf.Digit}},
		})
	}

	// Note when the participant can hear the agent
	callback.OnLocalTrackSubscribed = func(*lksdk.LocalTrackPublication, *lksdk.LocalParticipant) {
		c.readyOnce.Do(func() { close(c.ready) })
	}

	// End the call when the participant leaves
	callback.OnParticipantDisconnected = func(participant *lksdk.RemoteParticipant) {
		if participant.Identity() == participantIdentity {
			c.finish(nil)
		}
	}

	// End the call if LiveKit disconnects
	callback.OnDisconnected = func() {
		c.finish(errors.New("disconnected from LiveKit"))
	}

	// Join the room
	c.room = lksdk.NewRoom(callback)
	err = c.room.JoinWithContext(ctx, url, lksdk.ConnectInfo{
		APIKey:              apiKey,
		APISecret:           apiSecret,
		RoomName:            roomName,
		ParticipantIdentity: agentIdentity,
	})
	if err != nil {
		output.Close()
		return nil, fmt.Errorf("join room: %w", err)
	}

	// Publish the agent's audio
	_, err = c.room.LocalParticipant.PublishTrack(output, &lksdk.TrackPublicationOptions{Name: "agent"})
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("publish agent track: %w", err)
	}

	return c, nil
}

// WaitReady waits until the participant can hear the agent, so that the
// agent's first words are not lost.
//
// Parameters:
//   - ctx: stops waiting early if it is cancelled or times out
//
// Returns:
//   - nil once the participant can hear the agent
//   - an error if the participant leaves first or ctx ends
func (c *connection) WaitReady(ctx context.Context) error {
	select {
	case <-c.ready:
		return nil
	case <-c.done:
		return errors.New("participant left before the audio started")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ReadAudio returns the participant's next chunk of audio.
//
// Parameters:
//   - ctx: stops waiting early if it is cancelled
//
// Returns:
//   - the next chunk of audio
//   - io.EOF once the call ends, or an error if ctx ends
func (c *connection) ReadAudio(ctx context.Context) ([]byte, error) {
	select {
	case audio := <-c.input:
		return audio, nil
	case <-c.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// WriteAudio queues the agent's audio behind any audio still playing.
//
// Parameters:
//   - audio: the agent's audio, in the format of telephony.Audio
//
// Returns:
//   - nil once the audio is queued
//   - an error if the call has ended
func (c *connection) WriteAudio(_ context.Context, audio []byte) error {
	// Convert the bytes to audio samples
	sample := make(media.PCM16Sample, len(audio)/2)
	for i := range sample {
		sample[i] = int16(binary.LittleEndian.Uint16(audio[2*i:]))
	}
	return c.output.WriteSample(sample)
}

// ClearAudio drops the agent's queued audio.
//
// Returns:
//   - nil, always
func (c *connection) ClearAudio(context.Context) error {
	c.output.ClearQueue()
	return nil
}

// DrainAudio waits until the agent's queued audio has played.
//
// Parameters:
//   - ctx: drops the rest of the audio if it ends first
//
// Returns:
//   - nil once the audio has played
//   - an error if ctx ends first
func (c *connection) DrainAudio(ctx context.Context) error {
	played := make(chan struct{})
	go func() {
		c.output.WaitForPlayout()
		close(played)
	}()

	select {
	case <-played:
		return nil
	case <-ctx.Done():
		// Drop the rest, which also stops WaitForPlayout
		c.output.ClearQueue()
		return ctx.Err()
	}
}

// SendDigit sends one DTMF digit to the participant.
//
// Parameters:
//   - code: the digit's DTMF code
//   - digit: the digit's character, such as "5" or "#"
//
// Returns:
//   - an error if LiveKit cannot send the digit
func (c *connection) SendDigit(code uint32, digit string) error {
	return c.room.LocalParticipant.PublishDTMF(code, digit)
}

// Done closes once the call ends.
//
// Returns:
//   - a channel that closes once the call ends
func (c *connection) Done() <-chan struct{} {
	return c.done
}

// Err reports why the call failed.
//
// Returns:
//   - the reason the call failed, or nil if it ended normally or has not ended
func (c *connection) Err() error {
	select {
	case <-c.done:
		return c.err
	default:
		return nil
	}
}

// Close leaves the room.
func (c *connection) Close() {
	c.finish(nil)
}

// finish ends the call once, and remembers why.
//
// Parameters:
//   - err: why the call failed, or nil for a normal hangup
func (c *connection) finish(err error) {
	c.doneOnce.Do(func() {
		c.err = err
		close(c.done)
		c.output.Close()

		// Disconnect in the background, because callbacks must not block
		go c.room.Disconnect()
	})
}

type audioInput chan []byte

// WriteSample queues one chunk of the participant's audio for ReadAudio. If
// ReadAudio has fallen behind, as it does before the conversation starts, the
// chunk is dropped.
//
// Parameters:
//   - sample: the participant's decoded audio
//
// Returns:
//   - nil, even when the chunk is dropped
func (input audioInput) WriteSample(sample media.PCM16Sample) error {
	// Convert the audio samples to bytes
	audio := make([]byte, 2*len(sample))
	for i, value := range sample {
		binary.LittleEndian.PutUint16(audio[2*i:], uint16(value))
	}

	// Drop the audio if the queue is full
	select {
	case input <- audio:
	default:
	}
	return nil
}

// Close does nothing, because ReadAudio stops when the call ends.
//
// Returns:
//   - nil, always
func (audioInput) Close() error {
	return nil
}
