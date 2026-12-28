package reconcile

import (
	// Standard Library
	"context"
	"net/http/httptest"
	"slices"
	"testing"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	// Protobuf
	"google.golang.org/protobuf/proto"

	// Twirp
	"github.com/twitchtv/twirp"
)

// Constants
const (
	testAPIKey     = "test-api-key"
	testAPISecret  = "test-api-secret"
	testTrunkID    = "ST_test"
	testRuleID     = "SDR_test"
	testNumber     = "+15550000001"
	testAddress    = "kamailio:5060"
	testRoomPrefix = "call"
)

type fakeLiveKit struct {
	livekit.SIP
	err      error
	requests []proto.Message
}

// UpdateSIPInboundTrunk records an inbound trunk update.
//
// Parameters:
//   - request: the update to record
//
// Returns:
//   - an empty trunk, which the bridge does not read
//   - err, which is nil unless the test sets it
func (f *fakeLiveKit) UpdateSIPInboundTrunk(_ context.Context, request *livekit.UpdateSIPInboundTrunkRequest) (*livekit.SIPInboundTrunkInfo, error) {
	f.requests = append(f.requests, request)
	return &livekit.SIPInboundTrunkInfo{}, f.err
}

// UpdateSIPOutboundTrunk records an outbound trunk update.
//
// Parameters:
//   - request: the update to record
//
// Returns:
//   - an empty trunk, which the bridge does not read
//   - err, which is nil unless the test sets it
func (f *fakeLiveKit) UpdateSIPOutboundTrunk(_ context.Context, request *livekit.UpdateSIPOutboundTrunkRequest) (*livekit.SIPOutboundTrunkInfo, error) {
	f.requests = append(f.requests, request)
	return &livekit.SIPOutboundTrunkInfo{}, f.err
}

// UpdateSIPDispatchRule records a dispatch rule update.
//
// Parameters:
//   - request: the update to record
//
// Returns:
//   - an empty rule, which the bridge does not read
//   - err, which is nil unless the test sets it
func (f *fakeLiveKit) UpdateSIPDispatchRule(_ context.Context, request *livekit.UpdateSIPDispatchRuleRequest) (*livekit.SIPDispatchRuleInfo, error) {
	f.requests = append(f.requests, request)
	return &livekit.SIPDispatchRuleInfo{}, f.err
}

// newTestClient returns a SIP client that sends every request to fake.
//
// Parameters:
//   - t: closes the server when the test ends
//   - fake: answers the SIP API requests
//
// Returns:
//   - a client that never contacts LiveKit
func newTestClient(t *testing.T, fake *fakeLiveKit) *lksdk.SIPClient {
	t.Helper()
	server := httptest.NewServer(livekit.NewSIPServer(fake))
	t.Cleanup(server.Close)

	return lksdk.NewSIPClient(server.URL, testAPIKey, testAPISecret)
}

// inboundTrunk returns an inbound trunk as LiveKit lists it.
//
// Parameters:
//   - number: the number that the trunk accepts calls to
//
// Returns:
//   - the trunk named "inbound" with testTrunkID
func inboundTrunk(number string) *livekit.SIPInboundTrunkInfo {
	return &livekit.SIPInboundTrunkInfo{
		SipTrunkId: testTrunkID,
		Name:       "inbound",
		Numbers:    []string{number},
	}
}

// outboundTrunk returns an outbound trunk as LiveKit lists it.
//
// Parameters:
//   - address: where the trunk sends its calls, as "host:port"
//
// Returns:
//   - the trunk named "outbound-twilio" with testTrunkID
func outboundTrunk(address string) *livekit.SIPOutboundTrunkInfo {
	return &livekit.SIPOutboundTrunkInfo{
		SipTrunkId: testTrunkID,
		Name:       "outbound-twilio",
		Address:    address,
		Numbers:    []string{testNumber},
		Headers:    map[string]string{"X-Carrier": "twilio"},
	}
}

// dispatchRule returns a dispatch rule as LiveKit lists it.
//
// Parameters:
//   - trunkIDs: the trunks whose calls the rule applies to
//
// Returns:
//   - the rule named "inbound" with testRuleID, which puts each call in its own room
func dispatchRule(trunkIDs ...string) *livekit.SIPDispatchRuleInfo {
	return &livekit.SIPDispatchRuleInfo{
		SipDispatchRuleId: testRuleID,
		Name:              "inbound",
		TrunkIds:          trunkIDs,
		Rule: &livekit.SIPDispatchRule{
			Rule: &livekit.SIPDispatchRule_DispatchRuleIndividual{
				DispatchRuleIndividual: &livekit.SIPDispatchRuleIndividual{RoomPrefix: testRoomPrefix},
			},
		},
	}
}

// expectRequests fails the test unless LiveKit received only the expected
// updates.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - fake: holds the updates that LiveKit received
//   - expected: the updates that LiveKit should have received, or none
func expectRequests(t *testing.T, fake *fakeLiveKit, expected ...proto.Message) {
	t.Helper()
	if !slices.EqualFunc(fake.requests, expected, proto.Equal) {
		t.Errorf("expected updates %v, got %v", expected, fake.requests)
	}
}

func TestInboundTrunkSendsNothingWhenItMatches(t *testing.T) {
	// Start with a matching trunk
	fake := &fakeLiveKit{}
	live := inboundTrunk(testNumber)
	declared := inboundTrunk(testNumber)

	// Reconcile the trunk
	if err := InboundTrunk(t.Context(), newTestClient(t, fake), live, declared); err != nil {
		t.Fatal(err)
	}

	// Check LiveKit received no update
	expectRequests(t, fake)
}

func TestInboundTrunkSendsOnlyChangedFields(t *testing.T) {
	// Start with an old phone number
	fake := &fakeLiveKit{}
	live := inboundTrunk("+15550000002")
	declared := inboundTrunk(testNumber)

	// Reconcile the trunk
	if err := InboundTrunk(t.Context(), newTestClient(t, fake), live, declared); err != nil {
		t.Fatal(err)
	}

	// Check the update has only the new number
	expectRequests(t, fake, &livekit.UpdateSIPInboundTrunkRequest{
		SipTrunkId: testTrunkID,
		Action: &livekit.UpdateSIPInboundTrunkRequest_Update{
			Update: &livekit.SIPInboundTrunkUpdate{Numbers: &livekit.ListUpdate{Set: []string{testNumber}}},
		},
	})
}

func TestInboundTrunkReportsRejectedUpdate(t *testing.T) {
	// Start with a LiveKit that rejects updates
	fake := &fakeLiveKit{err: twirp.NewError(twirp.InvalidArgument, "test error")}
	live := inboundTrunk("+15550000002")
	declared := inboundTrunk(testNumber)

	// Check the rejected update is reported
	if err := InboundTrunk(t.Context(), newTestClient(t, fake), live, declared); err == nil {
		t.Fatal("expected the rejected update to fail")
	}
}

func TestOutboundTrunkSendsNothingWhenItMatches(t *testing.T) {
	// Start with a matching trunk
	fake := &fakeLiveKit{}
	live := outboundTrunk(testAddress)
	declared := outboundTrunk(testAddress)

	// Reconcile the trunk
	replace, err := OutboundTrunk(t.Context(), newTestClient(t, fake), live, declared)
	if err != nil {
		t.Fatal(err)
	}

	// Check the trunk can stay
	if replace {
		t.Error("expected to keep the trunk")
	}

	// Check LiveKit received no update
	expectRequests(t, fake)
}

func TestOutboundTrunkSendsOnlyChangedFields(t *testing.T) {
	// Start with an old address
	fake := &fakeLiveKit{}
	live := outboundTrunk("old:5060")
	declared := outboundTrunk(testAddress)

	// Reconcile the trunk
	replace, err := OutboundTrunk(t.Context(), newTestClient(t, fake), live, declared)
	if err != nil {
		t.Fatal(err)
	}

	// Check the trunk can stay
	if replace {
		t.Error("expected to keep the trunk")
	}

	// Check the update has only the new address
	expectRequests(t, fake, &livekit.UpdateSIPOutboundTrunkRequest{
		SipTrunkId: testTrunkID,
		Action: &livekit.UpdateSIPOutboundTrunkRequest_Update{
			Update: &livekit.SIPOutboundTrunkUpdate{Address: proto.String(testAddress)},
		},
	})
}

func TestOutboundTrunkAsksToReplaceWhenHeadersDiffer(t *testing.T) {
	// Start with an old address and no header
	fake := &fakeLiveKit{}
	live := outboundTrunk("old:5060")
	live.Headers = nil
	declared := outboundTrunk(testAddress)

	// Reconcile the trunk
	replace, err := OutboundTrunk(t.Context(), newTestClient(t, fake), live, declared)
	if err != nil {
		t.Fatal(err)
	}

	// Check the trunk must be replaced
	if !replace {
		t.Error("expected to replace the trunk")
	}

	// Check LiveKit received no update
	expectRequests(t, fake)
}

func TestDispatchRuleSendsNothingWhenItMatches(t *testing.T) {
	// Start with a matching dispatch rule
	fake := &fakeLiveKit{}
	live := dispatchRule(testTrunkID)
	declared := dispatchRule(testTrunkID)

	// Reconcile the dispatch rule
	if err := DispatchRule(t.Context(), newTestClient(t, fake), live, declared); err != nil {
		t.Fatal(err)
	}

	// Check LiveKit received no update
	expectRequests(t, fake)
}

func TestDispatchRuleSendsOnlyChangedFields(t *testing.T) {
	// Start with a dispatch rule without trunk IDs
	fake := &fakeLiveKit{}
	live := dispatchRule()
	declared := dispatchRule(testTrunkID)

	// Reconcile the dispatch rule
	if err := DispatchRule(t.Context(), newTestClient(t, fake), live, declared); err != nil {
		t.Fatal(err)
	}

	// Check the update has only the trunk ID
	expectRequests(t, fake, &livekit.UpdateSIPDispatchRuleRequest{
		SipDispatchRuleId: testRuleID,
		Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
			Update: &livekit.SIPDispatchRuleUpdate{TrunkIds: &livekit.ListUpdate{Set: []string{testTrunkID}}},
		},
	})
}

func TestDispatchRuleReplacesOutdatedRoomRule(t *testing.T) {
	// List the change that makes each rule outdated
	for name, change := range map[string]func(*livekit.SIPDispatchRuleInfo){
		"old room prefix": func(r *livekit.SIPDispatchRuleInfo) {
			r.Rule.GetDispatchRuleIndividual().RoomPrefix = "old"
		},
		"room names without a random ending": func(r *livekit.SIPDispatchRuleInfo) {
			r.Rule.GetDispatchRuleIndividual().NoRandomness = true
		},
		"one room for every call": func(r *livekit.SIPDispatchRuleInfo) {
			r.Rule = &livekit.SIPDispatchRule{Rule: &livekit.SIPDispatchRule_DispatchRuleDirect{
				DispatchRuleDirect: &livekit.SIPDispatchRuleDirect{RoomName: "shared"},
			}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Start with the outdated room rule
			fake := &fakeLiveKit{}
			live := dispatchRule(testTrunkID)
			change(live)
			declared := dispatchRule(testTrunkID)

			// Reconcile the dispatch rule
			if err := DispatchRule(t.Context(), newTestClient(t, fake), live, declared); err != nil {
				t.Fatal(err)
			}

			// Check the update has only the room rule
			expectRequests(t, fake, &livekit.UpdateSIPDispatchRuleRequest{
				SipDispatchRuleId: testRuleID,
				Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
					Update: &livekit.SIPDispatchRuleUpdate{Rule: declared.Rule},
				},
			})
		})
	}
}
