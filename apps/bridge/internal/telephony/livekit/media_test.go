package livekit

import (
	// Standard Library
	"bytes"
	"errors"
	"io"
	"testing"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// LiveKit
	"github.com/livekit/media-sdk"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

func TestAudioInputWritesLittleEndianPCM(t *testing.T) {
	input := make(audioInput, 1)
	if err := input.WriteSample(media.PCM16Sample{1, -2}); err != nil {
		t.Fatal(err)
	}

	expected := []byte{0x01, 0x00, 0xFE, 0xFF}
	if audio := <-input; !bytes.Equal(audio, expected) {
		t.Fatalf("expected %v, got %v", expected, audio)
	}
}

func TestAudioInputDropsChunksWhenFull(t *testing.T) {
	input := make(audioInput, 1)
	if err := input.WriteSample(media.PCM16Sample{1}); err != nil {
		t.Fatal(err)
	}
	if err := input.WriteSample(media.PCM16Sample{2}); err != nil {
		t.Fatalf("expected a full queue to drop the chunk without error, got %v", err)
	}

	if audio := <-input; audio[0] != 1 {
		t.Errorf("expected the first chunk to be kept, got %v", audio)
	}
	if len(input) != 0 {
		t.Error("expected the second chunk to be dropped")
	}
}

func TestReadAudioReturnsEOFWhenCallEnds(t *testing.T) {
	c := &connection{input: make(audioInput), done: make(chan struct{})}
	close(c.done)

	if _, err := c.ReadAudio(t.Context()); err != io.EOF {
		t.Fatalf("expected io.EOF, got %v", err)
	}
}

func TestErrIsNilUntilCallEnds(t *testing.T) {
	failure := errors.New("disconnected")
	c := &connection{done: make(chan struct{}), err: failure}
	if err := c.Err(); err != nil {
		t.Fatalf("expected nil before the call ends, got %v", err)
	}

	close(c.done)
	if err := c.Err(); err != failure {
		t.Fatalf("expected %v after the call ends, got %v", failure, err)
	}
}

func TestPublishDTMFPublishesParticipantDigits(t *testing.T) {
	var published []*callsv1.CallEvent
	onDataPacket := publishDTMF("test-call", "participant", func(event *callsv1.CallEvent) {
		published = append(published, event)
	})

	onDataPacket(&livekit.SipDTMF{Digit: "#"}, lksdk.DataReceiveParams{SenderIdentity: "participant"})

	expected := &callsv1.CallEvent{
		CallId: "test-call",
		Event:  &callsv1.CallEvent_DtmfReceived{DtmfReceived: &callsv1.DtmfReceived{Digits: "#"}},
	}
	if len(published) != 1 || !proto.Equal(published[0], expected) {
		t.Fatalf("expected %v, got %v", expected, published)
	}
}

func TestPublishDTMFIgnoresOtherPackets(t *testing.T) {
	var published []*callsv1.CallEvent
	onDataPacket := publishDTMF("test-call", "participant", func(event *callsv1.CallEvent) {
		published = append(published, event)
	})

	onDataPacket(&livekit.SipDTMF{Digit: "1"}, lksdk.DataReceiveParams{SenderIdentity: "someone-else"})
	onDataPacket(&lksdk.UserDataPacket{}, lksdk.DataReceiveParams{SenderIdentity: "participant"})

	if len(published) != 0 {
		t.Fatalf("expected no events, got %v", published)
	}
}
