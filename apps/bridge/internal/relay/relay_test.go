package relay

import (
	// Standard Library
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	// Internal
	"bridge/internal/agents"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

// Constants
const testAgentID = "agent-test"

// Participant Names
var participantNames = map[callsv1.ParticipantKind]string{
	callsv1.ParticipantKind_PARTICIPANT_KIND_SIP:   "participant",
	callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT: "agent",
}

type fakeRecorder struct {
	steps []string
}

// record adds one step to the list of what happened.
//
// Parameters:
//   - step: what happened, in a few words
func (r *fakeRecorder) record(step string) {
	r.steps = append(r.steps, step)
}

// PublishParticipantJoined records who joined.
//
// Parameters:
//   - kind: who joined
func (r *fakeRecorder) PublishParticipantJoined(kind callsv1.ParticipantKind) {
	r.record(participantNames[kind] + " joined")
}

// PublishParticipantLeft records who left.
//
// Parameters:
//   - kind: who left
func (r *fakeRecorder) PublishParticipantLeft(kind callsv1.ParticipantKind) {
	r.record(participantNames[kind] + " left")
}

// PublishAgentSaid records what the agent said.
//
// Parameters:
//   - text: what the agent said
func (r *fakeRecorder) PublishAgentSaid(text string) {
	r.record("agent said " + text)
}

// PublishAgentHeard records what the agent heard.
//
// Parameters:
//   - text: what the agent heard
func (r *fakeRecorder) PublishAgentHeard(text string) {
	r.record("agent heard " + text)
}

// PublishDtmfSent records the published digits.
//
// Parameters:
//   - digits: the digits the agent sent
func (r *fakeRecorder) PublishDtmfSent(digits string) {
	r.record("digits published " + digits)
}

type fakeCall struct {
	telephony.Call
	recorder *fakeRecorder
	audio    chan []byte
	done     chan struct{}
	err      error
	endErr   error
}

// ReadAudio returns the participant's queued audio.
//
// Parameters:
//   - ctx: stops waiting for audio when it ends
//
// Returns:
//   - the next queued audio
//   - nil, or ctx's error if it ends first
func (c *fakeCall) ReadAudio(ctx context.Context) ([]byte, error) {
	select {
	case audio := <-c.audio:
		return audio, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// WriteAudio records that the agent's audio was played.
//
// Returns:
//   - nil, always
func (c *fakeCall) WriteAudio(context.Context, []byte) error {
	c.recorder.record("audio played")
	return nil
}

// ClearAudio records that the agent's audio was cleared.
//
// Returns:
//   - nil, always
func (c *fakeCall) ClearAudio(context.Context) error {
	c.recorder.record("audio cleared")
	return nil
}

// DrainAudio records that the agent's last words finished playing.
//
// Returns:
//   - nil, always
func (c *fakeCall) DrainAudio(context.Context) error {
	c.recorder.record("audio finished")
	return nil
}

// SendDTMF records the pressed digits.
//
// Parameters:
//   - digits: the keys to record
//
// Returns:
//   - nil, always
func (c *fakeCall) SendDTMF(_ context.Context, digits string) error {
	c.recorder.record("digits pressed " + digits)
	return nil
}

// End records that the bridge hung up.
//
// Returns:
//   - endErr, which is nil unless the test sets it
func (c *fakeCall) End(context.Context) error {
	c.recorder.record("hung up")
	return c.endErr
}

// Done tells the bridge when the participant is gone.
//
// Returns:
//   - a channel that the test closes to end the call
func (c *fakeCall) Done() <-chan struct{} { return c.done }

// Err returns why the call was lost.
//
// Returns:
//   - err, which is nil unless the test sets it
func (c *fakeCall) Err() error { return c.err }

type fakeSession struct {
	agents.Session
	recorder *fakeRecorder
	events   chan agents.Event
	heard    []byte
	startErr error
	err      error
}

// Start pretends to connect to the agent.
//
// Returns:
//   - startErr, which is nil unless the test sets it
func (s *fakeSession) Start(context.Context) error { return s.startErr }

// SendAudio keeps the audio, then ends the session so that the test can finish.
//
// Parameters:
//   - audio: the participant's audio
//
// Returns:
//   - nil, always
func (s *fakeSession) SendAudio(_ context.Context, audio []byte) error {
	s.heard = audio
	close(s.events)
	return nil
}

// Events delivers the agent's queued events.
//
// Returns:
//   - a channel that the test closes to end the session
func (s *fakeSession) Events() <-chan agents.Event { return s.events }

// Err returns why the session failed.
//
// Returns:
//   - err, which is nil unless the test sets it
func (s *fakeSession) Err() error { return s.err }

// Close records that the session was closed.
//
// Returns:
//   - nil, always
func (s *fakeSession) Close(context.Context) error {
	s.recorder.record("session closed")
	return nil
}

type fakeProvider struct {
	agents.Provider
	session *fakeSession
	err     error
}

// NewSession returns the test's session.
//
// Returns:
//   - the session that the test sets
//   - err, which is nil unless the test sets it
func (p fakeProvider) NewSession(context.Context, agents.SessionConfig) (agents.Session, error) {
	return p.session, p.err
}

// newFakes returns both sides of a conversation, and one list of what happens.
//
// Returns:
//   - the participant's side
//   - the agent's side, with room for queued events
//   - the recorder that lists what both sides do, in order
func newFakes() (*fakeCall, *fakeSession, *fakeRecorder) {
	recorder := &fakeRecorder{}
	call := &fakeCall{recorder: recorder, audio: make(chan []byte, 1), done: make(chan struct{})}
	session := &fakeSession{recorder: recorder, events: make(chan agents.Event, 10)}
	return call, session, recorder
}

// expectSteps fails the test unless only the expected steps happened, in order.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - recorder: lists what happened
//   - expected: what should have happened
func expectSteps(t *testing.T, recorder *fakeRecorder, expected ...string) {
	t.Helper()
	if !slices.Equal(recorder.steps, expected) {
		t.Errorf("expected steps %q, got %q", expected, recorder.steps)
	}
}

func TestConnectCarriesOutAgentEvents(t *testing.T) {
	// Queue one of each agent event
	call, session, recorder := newFakes()
	session.events <- agents.Event{Type: agents.AudioOutput, Audio: []byte{1, 2}}
	session.events <- agents.Event{Type: agents.Transcript, Role: agents.Assistant, Text: "Hi"}
	session.events <- agents.Event{Type: agents.Transcript, Role: agents.User, Text: "Hello"}
	session.events <- agents.Event{Type: agents.ClearAudio}
	session.events <- agents.Event{Type: agents.SendDTMF, Digits: "1#"}
	close(session.events)

	// Run the conversation
	if _, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder); err != nil {
		t.Fatal(err)
	}

	// Check what happened
	expectSteps(t, recorder,
		"agent joined",
		"audio played",
		"agent said Hi",
		"agent heard Hello",
		"audio cleared",
		"digits pressed 1#",
		"digits published 1#",
		"agent left",
		"audio finished",
		"session closed",
		"hung up",
		"participant left",
	)
}

func TestConnectSendsParticipantAudioToAgent(t *testing.T) {
	// Queue audio from the participant
	call, session, recorder := newFakes()
	call.audio <- []byte{1, 2}

	// Run the conversation for up to a second
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := Connect(ctx, call, fakeProvider{session: session}, testAgentID, recorder); err != nil {
		t.Fatal(err)
	}

	// Check the agent heard the audio
	if !bytes.Equal(session.heard, []byte{1, 2}) {
		t.Errorf("expected [1 2], got %v", session.heard)
	}
}

func TestConnectHangsUpWhenAgentEndsCall(t *testing.T) {
	// Start with an agent that ends the call
	call, session, recorder := newFakes()
	session.events <- agents.Event{Type: agents.EndCall}

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)
	if err != nil {
		t.Fatal(err)
	}

	// Check the agent ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_AGENT {
		t.Errorf("expected the agent to end the call, got %s", endedBy)
	}

	// Check what happened
	expectSteps(t, recorder, "agent joined", "agent left", "audio finished", "session closed", "hung up", "participant left")
}

func TestConnectHangsUpWhenAgentEndsSession(t *testing.T) {
	// Start with an agent that ends its session
	call, session, recorder := newFakes()
	close(session.events)

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)
	if err != nil {
		t.Fatal(err)
	}

	// Check the agent ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_AGENT {
		t.Errorf("expected the agent to end the call, got %s", endedBy)
	}

	// Check what happened
	expectSteps(t, recorder, "agent joined", "agent left", "audio finished", "session closed", "hung up", "participant left")
}

func TestConnectClosesSessionWhenParticipantHangsUp(t *testing.T) {
	// Start with a participant who hangs up
	call, session, recorder := newFakes()
	close(call.done)

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)
	if err != nil {
		t.Fatal(err)
	}

	// Check the participant ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_SIP {
		t.Errorf("expected the participant to end the call, got %s", endedBy)
	}

	// Check what happened
	expectSteps(t, recorder, "agent joined", "participant left", "agent left", "session closed", "hung up")
}

func TestConnectHangsUpWhenSessionCannotBeCreated(t *testing.T) {
	// Start with a session that cannot be created
	call, _, recorder := newFakes()
	failure := errors.New("agent unavailable")

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{err: failure}, testAgentID, recorder)

	// Check the platform ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM || !errors.Is(err, failure) {
		t.Errorf("expected the platform to end the call with %v, got %s and %v", failure, endedBy, err)
	}

	// Check what happened
	expectSteps(t, recorder, "hung up", "participant left")
}

func TestConnectHangsUpWhenSessionCannotStart(t *testing.T) {
	// Start with a session that cannot start
	call, session, recorder := newFakes()
	session.startErr = errors.New("agent unavailable")

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	// Check the platform ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM || !errors.Is(err, session.startErr) {
		t.Errorf("expected the platform to end the call with %v, got %s and %v", session.startErr, endedBy, err)
	}

	// Check what happened
	expectSteps(t, recorder, "session closed", "hung up", "participant left")
}

func TestConnectHangsUpWhenAgentFails(t *testing.T) {
	// Start with an agent that fails
	call, session, recorder := newFakes()
	session.err = errors.New("agent failed")
	close(session.events)

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	// Check the platform ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM || !errors.Is(err, session.err) {
		t.Errorf("expected the platform to end the call with %v, got %s and %v", session.err, endedBy, err)
	}

	// Check what happened
	expectSteps(t, recorder, "agent joined", "agent left", "session closed", "hung up", "participant left")
}

func TestConnectHangsUpWhenCallIsLost(t *testing.T) {
	// Start with a call that loses its connection
	call, session, recorder := newFakes()
	call.err = errors.New("disconnected")
	close(call.done)

	// Run the conversation
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	// Check the platform ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM || !errors.Is(err, call.err) {
		t.Errorf("expected the platform to end the call with %v, got %s and %v", call.err, endedBy, err)
	}

	// Check what happened
	expectSteps(t, recorder, "agent joined", "agent left", "session closed", "hung up", "participant left")
}

func TestConnectHangsUpWhenCancelled(t *testing.T) {
	// Start with a conversation that is cancelled
	call, session, recorder := newFakes()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Run the conversation
	endedBy, err := Connect(ctx, call, fakeProvider{session: session}, testAgentID, recorder)

	// Check the platform ended the call
	if endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM || !errors.Is(err, context.Canceled) {
		t.Errorf("expected the platform to end the call with %v, got %s and %v", context.Canceled, endedBy, err)
	}

	// Check what happened
	expectSteps(t, recorder, "agent joined", "agent left", "session closed", "hung up", "participant left")
}

func TestConnectReportsFailedHangUp(t *testing.T) {
	// Start with a call that cannot be hung up
	call, session, recorder := newFakes()
	call.endErr = errors.New("hang up failed")
	close(session.events)

	// Run the conversation
	_, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	// Check the error was reported
	if !errors.Is(err, call.endErr) {
		t.Errorf("expected %v, got %v", call.endErr, err)
	}

	// Check the participant never left
	expectSteps(t, recorder, "agent joined", "agent left", "audio finished", "session closed", "hung up")
}
