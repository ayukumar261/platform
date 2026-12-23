package outbound

import (
	// Standard Library
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	// Internal
	"bridge/internal/events"
	"bridge/internal/telephony"

	// Call Requests
	callsv1 "proto/gen/go/calls/v1"

	// UUID
	"github.com/google/uuid"

	// NATS
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// Constants
const (
	stream       = "CALL_REQUESTS"
	consumerName = "bridge"
	ackTimeout   = 5 * time.Second
	retryDelay   = 5 * time.Second
)

// Phone Pattern
var phonePattern = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

// Carrier Names
var carrierNames = map[callsv1.Carrier]string{
	callsv1.Carrier_CARRIER_TELNYX: "telnyx",
	callsv1.Carrier_CARRIER_TWILIO: "twilio",
}

// Provider Names
var providerNames = map[callsv1.Provider]string{
	callsv1.Provider_PROVIDER_CARTESIA: "cartesia",
}

type Request struct {
	RoomName        string
	From            string
	To              string
	Carrier         string
	Provider        string
	ProviderAgentID string
}

type Consumer struct {
	conn      *nats.Conn
	jetStream jetstream.JetStream
	dial      func(Request)
	publish   events.Publish
}

// NewConsumer connects to NATS, and keeps reconnecting in the background if
// the server goes away. It reads no requests until Run is called.
//
// Parameters:
//   - url: the NATS server's address
//   - dial: starts one call in the background, and must return quickly
//   - publish: queues the CallFailed event of a rejected request
//
// Returns:
//   - a consumer for call requests
//   - an error if the connection settings are invalid
func NewConsumer(url string, dial func(Request), publish events.Publish) (*Consumer, error) {
	conn, err := nats.Connect(url, nats.Name("bridge"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		return nil, err
	}

	jetStream, err := jetstream.New(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Consumer{conn: conn, jetStream: jetStream, dial: dial, publish: publish}, nil
}

// Run dials the queued call requests until ctx is cancelled, then disconnects.
// If NATS or the queue is unavailable, it logs the error and tries again.
//
// Parameters:
//   - ctx: stops taking requests once it is cancelled
func (c *Consumer) Run(ctx context.Context) {
	defer c.conn.Close()
	for {
		err := c.read(ctx)
		if ctx.Err() != nil {
			return
		}
		slog.Error("Read call requests failed", "error", err)

		// Wait before retrying
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

// read handles call requests one at a time until something goes wrong.
//
// Parameters:
//   - ctx: stops reading once it is cancelled
//
// Returns:
//   - the error that stopped it, never nil
func (c *Consumer) read(ctx context.Context) error {
	consumer, err := c.jetStream.Consumer(ctx, stream, consumerName)
	if err != nil {
		return fmt.Errorf("find consumer: %w", err)
	}

	// Take one request at a time
	messages, err := consumer.Messages(jetstream.PullMaxMessages(1))
	if err != nil {
		return fmt.Errorf("read messages: %w", err)
	}
	defer messages.Stop()

	for {
		message, err := messages.Next(jetstream.NextContext(ctx))
		if err != nil {
			return fmt.Errorf("next message: %w", err)
		}
		c.handle(ctx, message)
	}
}

// handle takes one call request off the queue, then dials it.
//
// The steps are:
//  1. Check the request. If it is invalid, mark its call as failed and drop it.
//  2. Acknowledge it, and wait for NATS to confirm.
//  3. Dial it.
//
// The order means that no request is dialed twice. If the bridge stops after
// step 2, or NATS does not confirm, the call may never be dialed.
//
// Parameters:
//   - ctx: leaves the request in the queue if it is already cancelled
//   - message: the message that holds the request
func (c *Consumer) handle(ctx context.Context, message jetstream.Msg) {
	callID, request, err := parseRequest(message.Data())
	if err != nil {
		slog.Error("Call request rejected", "call_id", callID, "error", err)

		// Mark the call as failed
		if callID != "" {
			c.publish(&callsv1.CallEvent{
				CallId: callID,
				Event:  &callsv1.CallEvent_CallFailed{CallFailed: &callsv1.CallFailed{Message: err.Error()}},
			})
		}
		if err := message.Term(); err != nil {
			slog.Error("Drop call request failed", "error", err)
		}
		return
	}

	// Leave the request in the queue when stopping
	if ctx.Err() != nil {
		return
	}

	// Acknowledge the request
	acknowledge, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackTimeout)
	defer cancel()
	if err := message.DoubleAck(acknowledge); err != nil {
		slog.Error("Acknowledge call request failed", "call_id", callID, "error", err)
		return
	}

	c.dial(request)
}

// parseRequest decodes a call request and checks that it can be dialed. Its
// errors leave out the phone numbers, because they are logged and stored.
//
// Parameters:
//   - data: the Protobuf bytes from the API
//
// Returns:
//   - the call ID, or "" if it is missing or invalid
//   - the request, ready to dial
//   - an error naming the first invalid field
func parseRequest(data []byte) (string, Request, error) {
	var request callsv1.CallRequest
	if err := proto.Unmarshal(data, &request); err != nil {
		return "", Request{}, fmt.Errorf("decode call request: %w", err)
	}

	// Check the call ID and numbers
	if err := uuid.Validate(request.CallId); err != nil {
		return "", Request{}, errors.New("invalid call ID")
	}
	if !phonePattern.MatchString(request.From) {
		return request.CallId, Request{}, errors.New("invalid from number")
	}
	if !phonePattern.MatchString(request.To) {
		return request.CallId, Request{}, errors.New("invalid to number")
	}

	// Check the carrier and agent
	carrier, ok := carrierNames[request.Carrier]
	if !ok {
		return request.CallId, Request{}, fmt.Errorf("unknown carrier %s", request.Carrier)
	}
	provider, ok := providerNames[request.Provider]
	if !ok {
		return request.CallId, Request{}, fmt.Errorf("unknown provider %s", request.Provider)
	}
	if strings.TrimSpace(request.ProviderAgentId) == "" {
		return request.CallId, Request{}, errors.New("missing provider agent ID")
	}

	return request.CallId, Request{
		RoomName:        telephony.RoomName(request.To, request.CallId),
		From:            request.From,
		To:              request.To,
		Carrier:         carrier,
		Provider:        provider,
		ProviderAgentID: request.ProviderAgentId,
	}, nil
}
