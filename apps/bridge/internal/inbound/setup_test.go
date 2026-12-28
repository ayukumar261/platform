package inbound

import (
	// Standard Library
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	// Internal
	"bridge/internal/telephony"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// Constants
const (
	testTrunkID = "ST_test"
	testRuleID  = "SDR_test"
)

type fakeLiveKit struct {
	livekit.SIP
	trunks        []*livekit.SIPInboundTrunkInfo
	dispatchRules []*livekit.SIPDispatchRuleInfo
	calls         []string
}

// ListSIPInboundTrunk lists the saved trunks.
//
// Returns:
//   - every trunk that the fake holds
//   - nil, always
func (f *fakeLiveKit) ListSIPInboundTrunk(context.Context, *livekit.ListSIPInboundTrunkRequest) (*livekit.ListSIPInboundTrunkResponse, error) {
	f.calls = append(f.calls, "ListSIPInboundTrunk")
	return &livekit.ListSIPInboundTrunkResponse{Items: f.trunks}, nil
}

// CreateSIPInboundTrunk saves a new trunk with testTrunkID.
//
// Parameters:
//   - request: holds the trunk to save
//
// Returns:
//   - the saved trunk
//   - nil, always
func (f *fakeLiveKit) CreateSIPInboundTrunk(_ context.Context, request *livekit.CreateSIPInboundTrunkRequest) (*livekit.SIPInboundTrunkInfo, error) {
	f.calls = append(f.calls, "CreateSIPInboundTrunk")
	request.Trunk.SipTrunkId = testTrunkID
	f.trunks = append(f.trunks, request.Trunk)
	return request.Trunk, nil
}

// UpdateSIPInboundTrunk changes the saved trunk's phone numbers.
//
// Parameters:
//   - request: holds the new phone numbers
//
// Returns:
//   - the changed trunk
//   - nil, always
func (f *fakeLiveKit) UpdateSIPInboundTrunk(_ context.Context, request *livekit.UpdateSIPInboundTrunkRequest) (*livekit.SIPInboundTrunkInfo, error) {
	f.calls = append(f.calls, "UpdateSIPInboundTrunk")
	trunk := f.trunks[0]

	// Change the numbers if the update has any
	if numbers := request.GetUpdate().GetNumbers(); numbers != nil {
		trunk.Numbers = numbers.Set
	}
	return trunk, nil
}

// ListSIPDispatchRule lists the saved dispatch rules.
//
// Returns:
//   - every dispatch rule that the fake holds
//   - nil, always
func (f *fakeLiveKit) ListSIPDispatchRule(context.Context, *livekit.ListSIPDispatchRuleRequest) (*livekit.ListSIPDispatchRuleResponse, error) {
	f.calls = append(f.calls, "ListSIPDispatchRule")
	return &livekit.ListSIPDispatchRuleResponse{Items: f.dispatchRules}, nil
}

// CreateSIPDispatchRule saves a new dispatch rule with testRuleID.
//
// Parameters:
//   - request: holds the dispatch rule to save
//
// Returns:
//   - the saved dispatch rule
//   - nil, always
func (f *fakeLiveKit) CreateSIPDispatchRule(_ context.Context, request *livekit.CreateSIPDispatchRuleRequest) (*livekit.SIPDispatchRuleInfo, error) {
	f.calls = append(f.calls, "CreateSIPDispatchRule")
	request.DispatchRule.SipDispatchRuleId = testRuleID
	f.dispatchRules = append(f.dispatchRules, request.DispatchRule)
	return request.DispatchRule, nil
}

// UpdateSIPDispatchRule changes the saved dispatch rule.
//
// Parameters:
//   - request: holds the new trunk IDs, the new room rule, or both
//
// Returns:
//   - the changed dispatch rule
//   - nil, always
func (f *fakeLiveKit) UpdateSIPDispatchRule(_ context.Context, request *livekit.UpdateSIPDispatchRuleRequest) (*livekit.SIPDispatchRuleInfo, error) {
	f.calls = append(f.calls, "UpdateSIPDispatchRule")
	dispatchRule := f.dispatchRules[0]

	// Change the trunk IDs if there are any
	if trunkIDs := request.GetUpdate().GetTrunkIds(); trunkIDs != nil {
		dispatchRule.TrunkIds = trunkIDs.Set
	}

	// Change the room rule if there is one
	if rule := request.GetUpdate().GetRule(); rule != nil {
		dispatchRule.Rule = rule
	}
	return dispatchRule, nil
}

// inboundTrunks returns the one inbound trunk as LiveKit lists it.
//
// Parameters:
//   - number: the number that the trunk accepts calls to
//
// Returns:
//   - the trunk named "inbound" with testTrunkID
func inboundTrunks(number string) []*livekit.SIPInboundTrunkInfo {
	return []*livekit.SIPInboundTrunkInfo{{
		SipTrunkId: testTrunkID,
		Name:       trunkName,
		Numbers:    []string{number},
	}}
}

// dispatchRules returns the one dispatch rule as LiveKit lists it.
//
// Parameters:
//   - prefix: the start of each call room's name
//   - trunkID: the trunk whose calls the rule applies to
//
// Returns:
//   - the rule named "inbound" with testRuleID
func dispatchRules(prefix, trunkID string) []*livekit.SIPDispatchRuleInfo {
	return []*livekit.SIPDispatchRuleInfo{{
		SipDispatchRuleId: testRuleID,
		Name:              dispatchRuleName,
		TrunkIds:          []string{trunkID},
		Rule: &livekit.SIPDispatchRule{
			Rule: &livekit.SIPDispatchRule_DispatchRuleIndividual{
				DispatchRuleIndividual: &livekit.SIPDispatchRuleIndividual{RoomPrefix: prefix},
			},
		},
	}}
}

// setup runs Setup against fake.
//
// Parameters:
//   - t: closes the server when the test ends
//   - fake: answers the SIP API requests
//
// Returns:
//   - the error from Setup
func setup(t *testing.T, fake *fakeLiveKit) error {
	t.Helper()
	server := httptest.NewServer(livekit.NewSIPServer(fake))
	t.Cleanup(server.Close)

	return Setup(t.Context(), lksdk.NewSIPClient(server.URL, testAPIKey, testAPISecret))
}

// expectTrunks fails the test unless LiveKit has only the trunk that Setup
// wants.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - fake: holds the trunks after Setup ran
func expectTrunks(t *testing.T, fake *fakeLiveKit) {
	t.Helper()
	expected := inboundTrunks(phoneNumber)
	equal := slices.EqualFunc(fake.trunks, expected, func(a, b *livekit.SIPInboundTrunkInfo) bool {
		return proto.Equal(a, b)
	})
	if !equal {
		t.Errorf("expected trunks %v, got %v", expected, fake.trunks)
	}
}

// expectDispatchRules fails the test unless LiveKit has only the dispatch rule
// that Setup wants.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - fake: holds the dispatch rules after Setup ran
func expectDispatchRules(t *testing.T, fake *fakeLiveKit) {
	t.Helper()
	expected := dispatchRules(telephony.RoomPrefix, testTrunkID)
	equal := slices.EqualFunc(fake.dispatchRules, expected, func(a, b *livekit.SIPDispatchRuleInfo) bool {
		return proto.Equal(a, b)
	})
	if !equal {
		t.Errorf("expected dispatch rules %v, got %v", expected, fake.dispatchRules)
	}
}

func TestSetupCreatesTrunkAndDispatchRule(t *testing.T) {
	// Start with nothing in LiveKit
	fake := &fakeLiveKit{}

	// Run Setup
	if err := setup(t, fake); err != nil {
		t.Fatal(err)
	}

	// Check LiveKit has the trunk and dispatch rule
	expectTrunks(t, fake)
	expectDispatchRules(t, fake)
}

func TestSetupKeepsMatchingTrunkAndDispatchRule(t *testing.T) {
	// Start with a matching trunk and dispatch rule
	fake := &fakeLiveKit{
		trunks:        inboundTrunks(phoneNumber),
		dispatchRules: dispatchRules(telephony.RoomPrefix, testTrunkID),
	}

	// Run Setup
	if err := setup(t, fake); err != nil {
		t.Fatal(err)
	}

	// Check Setup changed nothing
	expected := []string{"ListSIPInboundTrunk", "ListSIPDispatchRule"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	// Check the trunk and dispatch rule are the same
	expectTrunks(t, fake)
	expectDispatchRules(t, fake)
}

func TestSetupUpdatesOutdatedTrunkAndDispatchRule(t *testing.T) {
	// Start with an outdated trunk and dispatch rule
	fake := &fakeLiveKit{
		trunks:        inboundTrunks("+17627013110"),
		dispatchRules: dispatchRules("call-", "ST_deleted"),
	}

	// Run Setup
	if err := setup(t, fake); err != nil {
		t.Fatal(err)
	}

	// Check Setup updated both and created nothing
	expected := []string{"ListSIPInboundTrunk", "UpdateSIPInboundTrunk", "ListSIPDispatchRule", "UpdateSIPDispatchRule"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	// Check the trunk has the new number
	expectTrunks(t, fake)

	// Check the dispatch rule has the new values
	expectDispatchRules(t, fake)
}

func TestSetupReportsFailingStep(t *testing.T) {
	// Close the server so the first request fails
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	// Run Setup
	err := Setup(t.Context(), lksdk.NewSIPClient(server.URL, testAPIKey, testAPISecret))

	// Check the error names the failed step
	if err == nil || !strings.Contains(err.Error(), "ensure inbound trunk") {
		t.Fatalf("expected an inbound trunk error, got %v", err)
	}
}
