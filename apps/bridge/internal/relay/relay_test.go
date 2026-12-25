package relay

import (
	// Standard Library
	"bytes"
	"context"
	"errors"
	"io"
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
const (
	testAgentID   = "test-agent"
	testSessionID = "test-session"
)

type fakeCall struct {
	audio   chan []byte
	done    chan struct{}
	err     error
	endErr  error
	actions []string
}

// ReadAudio returns queued caller audio, or io.EOF once the call ends.
//
// Parameters:
//   - ctx: stops waiting if it ends first
//
// Returns:
//   - the next queued audio
//   - io.EOF once the call ends, or ctx's error if it ends first
func (c *fakeCall) ReadAudio(ctx context.Context) ([]byte, error) {
	select {
	case audio := <-c.audio:
		return audio, nil
	case <-c.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// WriteAudio records a write.
//
// Returns:
//   - nil, always
func (c *fakeCall) WriteAudio(context.Context, []byte) error {
	c.actions = append(c.actions, "write")
	return nil
}

// ClearAudio records a clear.
//
// Returns:
//   - nil, always
func (c *fakeCall) ClearAudio(context.Context) error {
	c.actions = append(c.actions, "clear")
	return nil
}

// DrainAudio records a drain.
//
// Returns:
//   - nil, always
func (c *fakeCall) DrainAudio(context.Context) error {
	c.actions = append(c.actions, "drain")
	return nil
}

// SendDTMF records the digits.
//
// Parameters:
//   - digits: the keys to record
//
// Returns:
//   - nil, always
func (c *fakeCall) SendDTMF(_ context.Context, digits string) error {
	c.actions = append(c.actions, "dtmf "+digits)
	return nil
}

// End records the hangup and ends the call.
//
// Returns:
//   - endErr, which is nil unless the test sets it
func (c *fakeCall) End(context.Context) error {
	c.actions = append(c.actions, "end")
	c.hangUp()
	return c.endErr
}

// Info returns empty call details.
//
// Returns:
//   - an empty Info
func (c *fakeCall) Info() telephony.Info { return telephony.Info{} }

// Done closes once the call ends.
//
// Returns:
//   - a channel that closes once the call ends
func (c *fakeCall) Done() <-chan struct{} { return c.done }

// Err returns why the call failed.
//
// Returns:
//   - err, which is nil unless the test sets it
func (c *fakeCall) Err() error { return c.err }

// hangUp ends the call, as the caller hanging up would.
func (c *fakeCall) hangUp() {
	select {
	case <-c.done:
	default:
		close(c.done)
	}
}

type fakeSession struct {
	startErr error
	events   chan agents.Event
	err      error
	sent     chan []byte
	closed   bool
}

// Start pretends to connect to the agent.
//
// Returns:
//   - startErr, which is nil unless the test sets it
func (s *fakeSession) Start(context.Context) error { return s.startErr }

// ID returns testSessionID.
//
// Returns:
//   - the session's ID
func (*fakeSession) ID() string { return testSessionID }

// Events delivers the queued agent events.
//
// Returns:
//   - the channel of queued events
func (s *fakeSession) Events() <-chan agents.Event { return s.events }

// Err returns why the session failed.
//
// Returns:
//   - the error passed to end, or nil if the agent ended the session
func (s *fakeSession) Err() error { return s.err }

// end closes the session's events, as a provider does once the session is over.
//
// Parameters:
//   - err: why the session failed, or nil if the agent ended it
func (s *fakeSession) end(err error) {
	s.err = err
	close(s.events)
}

// SendAudio passes the audio to sent, or stops when ctx ends.
//
// Parameters:
//   - ctx: stops waiting if it ends first
//   - audio: the audio to pass to sent
//
// Returns:
//   - nil once sent receives the audio
//   - ctx's error if it ends first
func (s *fakeSession) SendAudio(ctx context.Context, audio []byte) error {
	select {
	case s.sent <- audio:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close records that the session closed.
//
// Returns:
//   - nil, always
func (s *fakeSession) Close(context.Context) error {
	s.closed = true
	return nil
}

type fakeProvider struct {
	session *fakeSession
	err     error
}

// Name returns the fake provider's name.
//
// Returns:
//   - "test", always
func (fakeProvider) Name() string { return "test" }

// NewSession returns the test's session, or err if the test sets it.
//
// Returns:
//   - session, or nil if err is set
//   - err, which is nil unless the test sets it
func (p fakeProvider) NewSession(context.Context, agents.SessionConfig) (agents.Session, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.session, nil
}

type fakeRecorder struct {
	published []string
}

// PublishParticipantJoined records the event.
//
// Parameters:
//   - kind: who joined
func (r *fakeRecorder) PublishParticipantJoined(kind callsv1.ParticipantKind) {
	r.published = append(r.published, "joined "+kind.String())
}

// PublishParticipantFailed records the event with its error.
//
// Parameters:
//   - kind: who failed
//   - err: what went wrong
func (r *fakeRecorder) PublishParticipantFailed(kind callsv1.ParticipantKind, err error) {
	r.published = append(r.published, "failed "+kind.String()+" "+err.Error())
}

// PublishParticipantLeft records the event.
//
// Parameters:
//   - kind: who left
func (r *fakeRecorder) PublishParticipantLeft(kind callsv1.ParticipantKind) {
	r.published = append(r.published, "left "+kind.String())
}

// PublishAgentSaid records the event with what the agent said.
//
// Parameters:
//   - text: what the agent said
func (r *fakeRecorder) PublishAgentSaid(text string) {
	r.published = append(r.published, "agent_said "+text)
}

// PublishAgentHeard records the event with what the agent heard.
//
// Parameters:
//   - text: what the agent heard
func (r *fakeRecorder) PublishAgentHeard(text string) {
	r.published = append(r.published, "agent_heard "+text)
}

// PublishDtmfSent records the event with the digits.
//
// Parameters:
//   - digits: the digits the agent sent
func (r *fakeRecorder) PublishDtmfSent(digits string) {
	r.published = append(r.published, "dtmf_sent "+digits)
}

// fakes returns a call and a session with the given agent events queued.
//
// Parameters:
//   - events: the events the session delivers, in order
//
// Returns:
//   - a call that is still connected
//   - a session with the events queued
func fakes(events ...agents.Event) (*fakeCall, *fakeSession) {
	call := &fakeCall{audio: make(chan []byte, 1), done: make(chan struct{})}
	session := &fakeSession{events: make(chan agents.Event, len(events)), sent: make(chan []byte, 1)}
	for _, event := range events {
		session.events <- event
	}
	return call, session
}

func TestConnectCarriesOutAgentEvents(t *testing.T) {
	call, session := fakes(
		agents.Event{Type: agents.AudioOutput, Audio: []byte{1, 2}},
		agents.Event{Type: agents.ClearAudio},
		agents.Event{Type: agents.SendDTMF, Digits: "1#"},
	)
	session.end(nil)

	if _, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, &fakeRecorder{}); err != nil {
		t.Fatal(err)
	}

	expected := []string{"write", "clear", "dtmf 1#", "drain", "end"}
	if !slices.Equal(call.actions, expected) {
		t.Errorf("expected %v, got %v", expected, call.actions)
	}
	if !session.closed {
		t.Error("expected the session to be closed")
	}
}

func TestConnectPublishesConversation(t *testing.T) {
	call, session := fakes(
		agents.Event{Type: agents.AudioOutput, Audio: []byte{1, 2}},
		agents.Event{Type: agents.Transcript, Role: agents.Assistant, Text: "Hi"},
		agents.Event{Type: agents.Transcript, Role: agents.User, Text: "Hello"},
		agents.Event{Type: agents.ClearAudio},
		agents.Event{Type: agents.SendDTMF, Digits: "1#"},
	)
	session.end(nil)

	recorder := &fakeRecorder{}
	if _, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder); err != nil {
		t.Fatal(err)
	}

	expected := []string{
		"joined PARTICIPANT_KIND_AGENT",
		"agent_said Hi",
		"agent_heard Hello",
		"dtmf_sent 1#",
		"left PARTICIPANT_KIND_AGENT",
		"left PARTICIPANT_KIND_SIP",
	}
	if !slices.Equal(recorder.published, expected) {
		t.Errorf("expected %v, got %v", expected, recorder.published)
	}
}

func TestConnectForwardsCallerAudio(t *testing.T) {
	call, session := fakes()
	result := make(chan error, 1)
	go func() {
		_, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, &fakeRecorder{})
		result <- err
	}()

	call.audio <- []byte{1, 2}
	select {
	case audio := <-session.sent:
		if !bytes.Equal(audio, []byte{1, 2}) {
			t.Errorf("expected [1 2], got %v", audio)
		}
	case <-time.After(time.Second):
		t.Fatal("caller audio did not reach the agent")
	}

	call.hangUp()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestConnectReportsAgentHangingUp(t *testing.T) {
	call, session := fakes(agents.Event{Type: agents.EndCall})

	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, &fakeRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	if endedBy != callsv1.EndedBy_ENDED_BY_AGENT {
		t.Errorf("expected the agent to end the call, got %s", endedBy)
	}
}

func TestConnectClosesSessionWhenCallerHangsUp(t *testing.T) {
	call, session := fakes()
	call.hangUp()

	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, &fakeRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	if endedBy != callsv1.EndedBy_ENDED_BY_SIP {
		t.Errorf("expected the caller to end the call, got %s", endedBy)
	}
	if !session.closed {
		t.Error("expected the session to be closed")
	}
}

func TestConnectPublishesParticipantLeavingFirstWhenCallerHangsUp(t *testing.T) {
	call, session := fakes()
	call.hangUp()

	recorder := &fakeRecorder{}
	Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	expected := []string{"joined PARTICIPANT_KIND_AGENT", "left PARTICIPANT_KIND_SIP", "left PARTICIPANT_KIND_AGENT"}
	if !slices.Equal(recorder.published, expected) {
		t.Errorf("expected %v, got %v", expected, recorder.published)
	}
}

func TestConnectPublishesAgentLeavingFirstWhenCallIsLost(t *testing.T) {
	call, session := fakes()
	call.err = errors.New("disconnected")
	call.hangUp()

	recorder := &fakeRecorder{}
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)
	if !errors.Is(err, call.err) || endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM {
		t.Fatalf("expected the platform to end the call with %v, got %s and %v", call.err, endedBy, err)
	}

	expected := []string{"joined PARTICIPANT_KIND_AGENT", "left PARTICIPANT_KIND_AGENT", "left PARTICIPANT_KIND_SIP"}
	if !slices.Equal(recorder.published, expected) {
		t.Errorf("expected %v, got %v", expected, recorder.published)
	}
}

func TestConnectReportsAgentEndingSession(t *testing.T) {
	call, session := fakes()
	session.end(nil)

	recorder := &fakeRecorder{}
	endedBy, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)
	if err != nil {
		t.Fatal(err)
	}
	if endedBy != callsv1.EndedBy_ENDED_BY_AGENT {
		t.Errorf("expected the agent to end the call, got %s", endedBy)
	}

	expected := []string{"joined PARTICIPANT_KIND_AGENT", "left PARTICIPANT_KIND_AGENT", "left PARTICIPANT_KIND_SIP"}
	if !slices.Equal(recorder.published, expected) || !slices.Equal(call.actions, []string{"drain", "end"}) {
		t.Errorf("expected %v and the call to drain and end, got %v and %v", expected, recorder.published, call.actions)
	}
}

func TestConnectHangsUpWhenSessionCannotBeCreated(t *testing.T) {
	call, _ := fakes()
	failure := errors.New("agent unavailable")

	recorder := &fakeRecorder{}
	if _, err := Connect(t.Context(), call, fakeProvider{err: failure}, testAgentID, recorder); !errors.Is(err, failure) {
		t.Fatalf("expected %v, got %v", failure, err)
	}

	expected := []string{"failed PARTICIPANT_KIND_AGENT agent unavailable", "left PARTICIPANT_KIND_SIP"}
	if !slices.Equal(call.actions, []string{"end"}) || !slices.Equal(recorder.published, expected) {
		t.Errorf("expected the call to end and %v, got %v and %v", expected, call.actions, recorder.published)
	}
}

func TestConnectHangsUpWhenStartFails(t *testing.T) {
	call, session := fakes()
	session.startErr = errors.New("agent unavailable")

	if _, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, &fakeRecorder{}); !errors.Is(err, session.startErr) {
		t.Fatalf("expected %v, got %v", session.startErr, err)
	}
	if !slices.Equal(call.actions, []string{"end"}) || !session.closed {
		t.Errorf("expected the call to end and the session to close, got %v", call.actions)
	}
}

func TestConnectPublishesStartFailure(t *testing.T) {
	call, session := fakes()
	session.startErr = errors.New("agent unavailable")

	recorder := &fakeRecorder{}
	Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	expected := []string{"failed PARTICIPANT_KIND_AGENT agent unavailable", "left PARTICIPANT_KIND_SIP"}
	if !slices.Equal(recorder.published, expected) {
		t.Errorf("expected %v, got %v", expected, recorder.published)
	}
}

func TestConnectPublishesAgentFailure(t *testing.T) {
	call, session := fakes()
	session.end(errors.New("agent unavailable"))

	recorder := &fakeRecorder{}
	Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder)

	expected := []string{"joined PARTICIPANT_KIND_AGENT", "failed PARTICIPANT_KIND_AGENT agent unavailable", "left PARTICIPANT_KIND_AGENT", "left PARTICIPANT_KIND_SIP"}
	if !slices.Equal(recorder.published, expected) {
		t.Errorf("expected %v, got %v", expected, recorder.published)
	}
}

func TestConnectHangsUpWhenAgentFails(t *testing.T) {
	failure := errors.New("agent failed")
	call, session := fakes()
	session.end(failure)

	if _, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, &fakeRecorder{}); !errors.Is(err, failure) {
		t.Fatalf("expected %v, got %v", failure, err)
	}
	if !slices.Equal(call.actions, []string{"end"}) || !session.closed {
		t.Errorf("expected the call to end and the session to close, got %v", call.actions)
	}
}

func TestConnectHangsUpWhenCancelled(t *testing.T) {
	call, session := fakes()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	endedBy, err := Connect(ctx, call, fakeProvider{session: session}, testAgentID, &fakeRecorder{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if endedBy != callsv1.EndedBy_ENDED_BY_PLATFORM {
		t.Errorf("expected the platform to end the call, got %s", endedBy)
	}
	if !slices.Equal(call.actions, []string{"end"}) || !session.closed {
		t.Errorf("expected the call to end and the session to close, got %v", call.actions)
	}
}

func TestConnectReportsFailedHangUp(t *testing.T) {
	call, session := fakes()
	session.end(nil)
	call.endErr = errors.New("hang up failed")

	recorder := &fakeRecorder{}
	if _, err := Connect(t.Context(), call, fakeProvider{session: session}, testAgentID, recorder); !errors.Is(err, call.endErr) {
		t.Fatalf("expected %v, got %v", call.endErr, err)
	}
	if slices.Contains(recorder.published, "left PARTICIPANT_KIND_SIP") {
		t.Errorf("expected no departure for a participant who may still be connected, got %v", recorder.published)
	}
}
