package relay

import (
	// Standard Library
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	// Internal
	"bridge/internal/agents"
	"bridge/internal/telephony"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"
)

// Constants
const (
	cleanupTimeout = 5 * time.Second
	drainTimeout   = 4 * time.Second
)

// Audio Format
var AudioFormat = agents.AudioFormat{Encoding: agents.PCM16LE, SampleRate: 16000, Channels: 1}

type Recorder interface {
	PublishParticipantJoined(kind callsv1.ParticipantKind)
	PublishParticipantFailed(kind callsv1.ParticipantKind, err error)
	PublishParticipantLeft(kind callsv1.ParticipantKind)
	PublishAgentSaid(text string)
	PublishAgentHeard(text string)
	PublishDtmfSent(digits string)
}

// Connect creates an agent and lets it talk on a call until one of them hangs
// up, something fails, or ctx is cancelled. Either way, it hangs up.
//
// Connect publishes what happens to the agent, and when each side leaves, so
// the first to leave is the side that hung up. An agent that joined always
// leaves, after ParticipantFailed if it failed. The phone leaves once it has hung up.
// recorder runs on the conversation's goroutine, so each Publish method must
// return quickly.
//
// Parameters:
//   - ctx: ends the conversation early if it is cancelled
//   - call: the answered phone call
//   - provider: creates the agent's session
//   - agentID: the provider's ID for the agent that talks on the call
//   - recorder: publishes what each side does
//
// Returns:
//   - who ended the call, which is the platform if something failed
//   - an error if either side fails or ctx is cancelled
func Connect(ctx context.Context, call telephony.Call, provider agents.Provider, agentID string, recorder Recorder) (endedBy callsv1.EndedBy, err error) {
	// Hang up, however the conversation ends
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), cleanupTimeout)
		defer stop()
		if endErr := call.End(cleanup); endErr != nil {
			err = errors.Join(err, endErr)
			return
		}

		// Skip a phone that already left
		if endedBy != callsv1.EndedBy_ENDED_BY_SIP {
			recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP)
		}
	}()

	session, err := provider.NewSession(ctx, agents.SessionConfig{AgentID: agentID, Audio: AudioFormat})
	if err != nil {
		recorder.PublishParticipantFailed(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT, err)
		return callsv1.EndedBy_ENDED_BY_PLATFORM, fmt.Errorf("create agent session: %w", err)
	}
	return converse(ctx, call, session, recorder)
}

// converse starts the agent and acts on its events until the call or the
// session ends. Either way, it closes the session.
//
// The steps are:
//  1. Start the session, so that the agent is ready before the caller is heard.
//  2. Send the caller's audio to the agent in the background.
//  3. Act on the agent's events until the call or the session ends.
//
// The session is over once its events stop. If session.Err says why it failed,
// converse publishes ParticipantFailed first. Otherwise the agent ended it, so
// it lets its last words play, as it does when the agent ends the call.
//
// Parameters:
//   - ctx: ends the conversation early if it is cancelled
//   - call: the answered phone call
//   - session: an unstarted session configured with AudioFormat
//   - recorder: publishes what happens to the agent and what it does
//
// Returns:
//   - who ended the call, which is the platform if something failed
//   - an error if either side fails or ctx is cancelled
func converse(ctx context.Context, call telephony.Call, session agents.Session, recorder Recorder) (endedBy callsv1.EndedBy, err error) {
	ctx, cancel := context.WithCancel(ctx)
	var forwarding sync.WaitGroup

	// Close the session, however the conversation ends
	defer func() {
		cancel()
		cleanup, stop := context.WithTimeout(context.Background(), cleanupTimeout)
		defer stop()
		err = errors.Join(err, session.Close(cleanup))
		forwarding.Wait()
	}()

	// Start the agent before listening to the caller
	if err := session.Start(ctx); err != nil {
		recorder.PublishParticipantFailed(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT, err)
		return callsv1.EndedBy_ENDED_BY_PLATFORM, fmt.Errorf("start agent session: %w", err)
	}
	recorder.PublishParticipantJoined(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)

	// Send the caller's audio to the agent in the background
	forwarding.Go(func() { handleAudio(ctx, call, session) })

	// Act on the agent's events until the call or the session ends
	for {
		select {
		case <-ctx.Done():
			recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
			return callsv1.EndedBy_ENDED_BY_PLATFORM, ctx.Err()
		case <-call.Done():
			// Stop if the connection was lost
			if err := call.Err(); err != nil {
				recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
				return callsv1.EndedBy_ENDED_BY_PLATFORM, err
			}

			recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_SIP)
			recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
			return callsv1.EndedBy_ENDED_BY_SIP, nil
		case event, ok := <-session.Events():
			// Stop if the session failed
			if !ok && session.Err() != nil {
				recorder.PublishParticipantFailed(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT, session.Err())
				recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
				return callsv1.EndedBy_ENDED_BY_PLATFORM, fmt.Errorf("agent session failed: %w", session.Err())
			}

			// Hang up once the agent ends the call or its session
			if !ok || event.Type == agents.EndCall {
				recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
				if err := drainAudio(ctx, call); err != nil {
					return callsv1.EndedBy_ENDED_BY_PLATFORM, err
				}
				return callsv1.EndedBy_ENDED_BY_AGENT, nil
			}

			if err := handleEvent(ctx, call, event, recorder); err != nil {
				recorder.PublishParticipantLeft(callsv1.ParticipantKind_PARTICIPANT_KIND_AGENT)
				return callsv1.EndedBy_ENDED_BY_PLATFORM, err
			}
		}
	}
}

// handleEvent carries out one agent event on the call, and publishes it once the
// call has carried it out.
//
// Parameters:
//   - ctx: stops the action early if it is cancelled
//   - call: the call to act on
//   - event: the agent's event, which is never EndCall
//   - recorder: publishes the event
//
// Returns:
//   - an error if the call failed to carry out the event
func handleEvent(ctx context.Context, call telephony.Call, event agents.Event, recorder Recorder) error {
	// Play the agent's audio on the call
	if event.Type == agents.AudioOutput {
		return call.WriteAudio(ctx, event.Audio)
	}

	// Drop any audio that is still waiting to play
	if event.Type == agents.ClearAudio {
		return call.ClearAudio(ctx)
	}

	// Press the keypad digits the agent chose
	if event.Type == agents.SendDTMF {
		if err := call.SendDTMF(ctx, event.Digits); err != nil {
			return err
		}
		recorder.PublishDtmfSent(event.Digits)
		return nil
	}

	// Publish what the agent said
	if event.Type == agents.Transcript && event.Role == agents.Assistant {
		recorder.PublishAgentSaid(event.Text)
	}

	// Publish what the agent heard
	if event.Type == agents.Transcript && event.Role == agents.User {
		recorder.PublishAgentHeard(event.Text)
	}
	return nil
}

// drainAudio lets the agent's last words play, but not forever.
//
// Parameters:
//   - ctx: stops waiting early if it is cancelled
//   - call: the call that plays the agent's audio
//
// Returns:
//   - nil once the audio has played or drainTimeout passes
//   - an error if the call cannot play the audio
func drainAudio(ctx context.Context, call telephony.Call) error {
	drain, cancel := context.WithTimeout(ctx, drainTimeout)
	defer cancel()
	return call.DrainAudio(drain)
}

// handleAudio sends the caller's audio to the agent until either side stops.
// It does not report errors, because Connect learns why from the call, the
// session's events, or ctx.
//
// Parameters:
//   - ctx: stops forwarding when it is cancelled
//   - call: the call to read the caller's audio from
//   - session: the session to send the audio to
func handleAudio(ctx context.Context, call telephony.Audio, session agents.Session) {
	for {
		audio, err := call.ReadAudio(ctx)
		if err != nil {
			return
		}
		if err := session.SendAudio(ctx, audio); err != nil {
			return
		}
	}
}
