package events

import (
	// Standard Library
	"errors"
	"fmt"
	"log/slog"
	"time"

	// Call Events
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"

	// NATS
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	// Protobuf
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Constants
const (
	stream     = "CALL_EVENTS"
	ackTimeout = 5 * time.Second
	maxPending = 1024
	stallWait  = time.Millisecond
)

type Publisher struct {
	conn      *nats.Conn
	jetStream jetstream.JetStream
}

type Publish func(event *callsv1.CallEvent)

// New connects to NATS, and keeps reconnecting in the background if the
// server goes away.
//
// Parameters:
//   - url: the NATS server's address
//
// Returns:
//   - a publisher for call events
//   - an error if the connection settings are invalid
func New(url string) (*Publisher, error) {
	// Connect to NATS and keep retrying
	conn, err := nats.Connect(url, nats.Name("bridge"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		return nil, err
	}

	// Log each event that JetStream does not confirm in time
	jetStream, err := jetstream.New(conn,
		jetstream.WithPublishAsyncMaxPending(maxPending),
		jetstream.WithPublishAsyncTimeout(ackTimeout),
		jetstream.WithPublishAsyncErrHandler(func(_ jetstream.JetStream, message *nats.Msg, _ error) {
			// Read the call ID from the event
			var event callsv1.CallEvent
			proto.Unmarshal(message.Data, &event)
			slog.Error("Publish call event failed", "call_id", event.CallId)
		}),
	)

	// Disconnect if JetStream setup fails
	if err != nil {
		conn.Close()
		return nil, err
	}

	return &Publisher{conn: conn, jetStream: jetStream}, nil
}

// Publish queues a call event for JetStream without waiting for it to be
// stored, and logs the event if it cannot be queued.
//
// Parameters:
//   - event: the event, which needs a call ID and a payload
func (p *Publisher) Publish(event *callsv1.CallEvent) {
	// Turn the event into a message
	message, err := encode(event)
	if err != nil {
		slog.Error("Encode call event failed", "call_id", event.GetCallId())
		return
	}

	// Drop the event rather than hold up the call when too many are waiting
	_, err = p.jetStream.PublishMsgAsync(message, jetstream.WithStallWait(stallWait))
	if err != nil {
		slog.Error("Publish call event failed", "call_id", event.CallId)
	}
}

// encode fills in an event's missing ID and time, and wraps it in a message.
//
// The subject is "calls.v1." and the payload's field name, such as
// calls.v1.agent_said. The event ID is also the message ID, so JetStream
// stores the message once even if it is resent. New IDs sort in the order they
// were made, which keeps events from the same millisecond in order.
//
// Parameters:
//   - event: the call event
//
// Returns:
//   - the message for JetStream
//   - an error if the event ID is invalid, a field is missing, or encoding fails
func encode(event *callsv1.CallEvent) (*nats.Msg, error) {
	// Require a call ID
	if event.GetCallId() == "" {
		return nil, errors.New("missing call ID")
	}

	// Find which kind of event this is
	reflection := event.ProtoReflect()
	payload := reflection.WhichOneof(reflection.Descriptor().Oneofs().ByName("event"))

	// Require a kind of event
	if payload == nil {
		return nil, errors.New("missing payload")
	}

	// Create an ID or check the given one
	if event.Id == "" {
		event.Id = uuid.Must(uuid.NewV7()).String()
	} else if id, err := uuid.Parse(event.Id); err != nil || len(event.Id) != len(id.String()) {
		return nil, errors.New("invalid event ID")
	}

	// Use the current time if none is given
	if event.OccurredAt == nil {
		event.OccurredAt = timestamppb.Now()
	}

	// Turn the event into bytes
	data, err := proto.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("marshal call event: %w", err)
	}

	// Address the message by the kind of event
	message := nats.NewMsg("calls.v1." + string(payload.Name()))
	message.Data = data

	// Tell JetStream to skip duplicates
	message.Header.Set(jetstream.MsgIDHeader, event.Id)

	// Tell JetStream which stream to use
	message.Header.Set(jetstream.ExpectedStreamHeader, stream)
	return message, nil
}

// Close waits a short time for JetStream to confirm queued events, then disconnects.
func (p *Publisher) Close() {
	// Wait until every event is confirmed or time runs out
	select {
	case <-p.jetStream.PublishAsyncComplete():
	case <-time.After(ackTimeout):
		slog.Error("Confirm call events failed")
	}

	// Disconnect from NATS
	p.conn.Close()
}
