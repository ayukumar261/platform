package livekit

import (
	// Standard Library
	"bytes"
	"errors"
	"io"
	"testing"

	// LiveKit
	"github.com/livekit/media-sdk"
)

func TestAudioInputWritesLittleEndianPCM(t *testing.T) {
	// Write a positive and a negative sample
	input := make(audioInput, 1)
	if err := input.WriteSample(media.PCM16Sample{1, -2}); err != nil {
		t.Fatal(err)
	}

	// Check each sample starts with its low byte
	expected := []byte{0x01, 0x00, 0xFE, 0xFF}
	if audio := <-input; !bytes.Equal(audio, expected) {
		t.Fatalf("expected %v, got %v", expected, audio)
	}
}

func TestAudioInputDropsChunksWhenFull(t *testing.T) {
	// Fill a queue that holds one chunk
	input := make(audioInput, 1)
	if err := input.WriteSample(media.PCM16Sample{1}); err != nil {
		t.Fatal(err)
	}

	// Write another chunk
	if err := input.WriteSample(media.PCM16Sample{2}); err != nil {
		t.Fatalf("expected a full queue to drop the chunk without error, got %v", err)
	}

	// Check the first chunk was kept
	if audio := <-input; audio[0] != 1 {
		t.Errorf("expected the first chunk to be kept, got %v", audio)
	}

	// Check the second chunk was dropped
	if len(input) != 0 {
		t.Error("expected the second chunk to be dropped")
	}
}

func TestReadAudioReturnsEOFWhenCallEnds(t *testing.T) {
	// End a call without audio
	c := &connection{input: make(audioInput), done: make(chan struct{})}
	close(c.done)

	// Check there is no more audio
	if _, err := c.ReadAudio(t.Context()); err != io.EOF {
		t.Fatalf("expected io.EOF, got %v", err)
	}
}

func TestErrIsNilUntilCallEnds(t *testing.T) {
	// Start with a connected call
	failure := errors.New("disconnected")
	c := &connection{done: make(chan struct{}), err: failure}

	// Check there is no error yet
	if err := c.Err(); err != nil {
		t.Fatalf("expected nil before the call ends, got %v", err)
	}

	// End the call
	close(c.done)

	// Check the error says why it ended
	if err := c.Err(); err != failure {
		t.Fatalf("expected %v after the call ends, got %v", failure, err)
	}
}
