package outbound

import (
	// Standard Library
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"

	// Protobuf
	"google.golang.org/protobuf/proto"
)

// Constants
const (
	testAPIKey          = "test-api-key"
	testAPISecret       = "test-api-secret"
	testKamailioAddress = "kamailio:5070"
)

// Trunk IDs
var testTrunkIDs = map[string]string{
	"telnyx": "ST_outbound-telnyx",
	"twilio": "ST_outbound-twilio",
}

type fakeLiveKit struct {
	livekit.SIP
	trunks []*livekit.SIPOutboundTrunkInfo
	calls  []string
}

// ListSIPOutboundTrunk lists the saved trunks.
//
// Returns:
//   - every trunk that the fake holds
//   - nil, always
func (f *fakeLiveKit) ListSIPOutboundTrunk(context.Context, *livekit.ListSIPOutboundTrunkRequest) (*livekit.ListSIPOutboundTrunkResponse, error) {
	f.calls = append(f.calls, "ListSIPOutboundTrunk")
	return &livekit.ListSIPOutboundTrunkResponse{Items: f.trunks}, nil
}

// CreateSIPOutboundTrunk saves a new trunk with an ID made from its name.
//
// Parameters:
//   - request: holds the trunk to save
//
// Returns:
//   - the saved trunk
//   - nil, always
func (f *fakeLiveKit) CreateSIPOutboundTrunk(_ context.Context, request *livekit.CreateSIPOutboundTrunkRequest) (*livekit.SIPOutboundTrunkInfo, error) {
	f.calls = append(f.calls, "CreateSIPOutboundTrunk")
	request.Trunk.SipTrunkId = "ST_" + request.Trunk.Name
	f.trunks = append(f.trunks, request.Trunk)
	return request.Trunk, nil
}

// UpdateSIPOutboundTrunk changes a saved trunk's address and phone numbers.
//
// Parameters:
//   - request: holds the trunk's ID, and its new address, phone numbers, or both
//
// Returns:
//   - the changed trunk
//   - nil, always
func (f *fakeLiveKit) UpdateSIPOutboundTrunk(_ context.Context, request *livekit.UpdateSIPOutboundTrunkRequest) (*livekit.SIPOutboundTrunkInfo, error) {
	f.calls = append(f.calls, "UpdateSIPOutboundTrunk")

	// Find the trunk to change
	index := slices.IndexFunc(f.trunks, func(trunk *livekit.SIPOutboundTrunkInfo) bool {
		return trunk.SipTrunkId == request.SipTrunkId
	})
	trunk := f.trunks[index]

	// Change the address if there is one
	if address := request.GetUpdate().Address; address != nil {
		trunk.Address = *address
	}

	// Change the numbers if the update has any
	if numbers := request.GetUpdate().GetNumbers(); numbers != nil {
		trunk.Numbers = numbers.Set
	}
	return trunk, nil
}

// DeleteSIPTrunk deletes a saved trunk.
//
// Parameters:
//   - request: holds the trunk's ID
//
// Returns:
//   - the deleted trunk's ID
//   - nil, always
func (f *fakeLiveKit) DeleteSIPTrunk(_ context.Context, request *livekit.DeleteSIPTrunkRequest) (*livekit.SIPTrunkInfo, error) {
	f.calls = append(f.calls, "DeleteSIPTrunk")
	f.trunks = slices.DeleteFunc(f.trunks, func(trunk *livekit.SIPOutboundTrunkInfo) bool {
		return trunk.SipTrunkId == request.SipTrunkId
	})
	return &livekit.SIPTrunkInfo{SipTrunkId: request.SipTrunkId}, nil
}

// outboundTrunks returns one outbound trunk per carrier as LiveKit lists them.
//
// Parameters:
//   - address: where each trunk sends its calls, as "host:port"
//   - number: the number that each trunk dials from
//
// Returns:
//   - the trunks named "outbound-<carrier>" with their IDs from testTrunkIDs
func outboundTrunks(address, number string) []*livekit.SIPOutboundTrunkInfo {
	var trunks []*livekit.SIPOutboundTrunkInfo
	for _, carrier := range carriers {
		trunks = append(trunks, &livekit.SIPOutboundTrunkInfo{
			SipTrunkId: testTrunkIDs[carrier],
			Name:       trunkName + "-" + carrier,
			Address:    address,
			Numbers:    []string{number},
			Headers:    map[string]string{"X-Carrier": carrier},
		})
	}
	return trunks
}

// setup runs Setup against fake.
//
// Parameters:
//   - t: closes the server when the test ends
//   - fake: answers the SIP API requests
//
// Returns:
//   - each carrier's trunk ID, from Setup
//   - the error from Setup
func setup(t *testing.T, fake *fakeLiveKit) (map[string]string, error) {
	t.Helper()
	server := httptest.NewServer(livekit.NewSIPServer(fake))
	t.Cleanup(server.Close)

	return Setup(t.Context(), lksdk.NewSIPClient(server.URL, testAPIKey, testAPISecret), testKamailioAddress)
}

// expectTrunks fails the test unless LiveKit has only the trunks that Setup
// wants, and Setup returned their IDs.
//
// Parameters:
//   - t: fails the test on a mismatch
//   - fake: holds the trunks after Setup ran
//   - trunkIDs: each carrier's trunk ID, from Setup
func expectTrunks(t *testing.T, fake *fakeLiveKit, trunkIDs map[string]string) {
	t.Helper()

	// Check LiveKit has one trunk per carrier
	expected := outboundTrunks(testKamailioAddress, PhoneNumber)
	equal := slices.EqualFunc(fake.trunks, expected, func(a, b *livekit.SIPOutboundTrunkInfo) bool {
		return proto.Equal(a, b)
	})
	if !equal {
		t.Errorf("expected trunks %v, got %v", expected, fake.trunks)
	}

	// Check Setup returned each trunk's ID
	if !maps.Equal(trunkIDs, testTrunkIDs) {
		t.Errorf("expected trunk IDs %v, got %v", testTrunkIDs, trunkIDs)
	}
}

func TestSetupCreatesTrunks(t *testing.T) {
	// Start with nothing in LiveKit
	fake := &fakeLiveKit{}

	// Run Setup
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	// Check LiveKit has a trunk per carrier
	expectTrunks(t, fake, trunkIDs)
}

func TestSetupKeepsMatchingTrunks(t *testing.T) {
	// Start with matching trunks
	fake := &fakeLiveKit{trunks: outboundTrunks(testKamailioAddress, PhoneNumber)}

	// Run Setup
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	// Check Setup changed nothing
	expected := []string{"ListSIPOutboundTrunk", "ListSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	// Check the trunks are the same
	expectTrunks(t, fake, trunkIDs)
}

func TestSetupUpdatesOutdatedTrunks(t *testing.T) {
	// Start with old addresses and phone numbers
	fake := &fakeLiveKit{trunks: outboundTrunks("kamailio:5060", "+17627013110")}

	// Run Setup
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	// Check Setup updated each trunk and created nothing
	expected := []string{"ListSIPOutboundTrunk", "UpdateSIPOutboundTrunk", "ListSIPOutboundTrunk", "UpdateSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	// Check each trunk has the new values
	expectTrunks(t, fake, trunkIDs)
}

func TestSetupReplacesTrunkWithoutCarrierHeader(t *testing.T) {
	// Start with a Twilio trunk without its header
	fake := &fakeLiveKit{trunks: outboundTrunks(testKamailioAddress, PhoneNumber)}
	fake.trunks[1].SipTrunkId = "ST_old"
	fake.trunks[1].Headers = nil

	// Run Setup
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	// Check Setup created the new trunk before deleting
	expected := []string{"ListSIPOutboundTrunk", "ListSIPOutboundTrunk", "CreateSIPOutboundTrunk", "DeleteSIPTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	// Check only the new trunk is left
	expectTrunks(t, fake, trunkIDs)
}

func TestSetupDeletesLeftoverTrunk(t *testing.T) {
	// Start with a leftover Telnyx trunk
	leftover := outboundTrunks(testKamailioAddress, PhoneNumber)[0]
	leftover.SipTrunkId = "ST_old"
	leftover.Headers = nil
	trunks := outboundTrunks(testKamailioAddress, PhoneNumber)
	fake := &fakeLiveKit{trunks: append([]*livekit.SIPOutboundTrunkInfo{leftover}, trunks...)}

	// Run Setup
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	// Check Setup deleted one trunk
	expected := []string{"ListSIPOutboundTrunk", "DeleteSIPTrunk", "ListSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	// Check only the leftover trunk is gone
	expectTrunks(t, fake, trunkIDs)
}

func TestSetupReportsFailingStep(t *testing.T) {
	// Close the server so the first request fails
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	// Run Setup
	_, err := Setup(t.Context(), lksdk.NewSIPClient(server.URL, testAPIKey, testAPISecret), testKamailioAddress)

	// Check the error names the failed step
	if err == nil || !strings.Contains(err.Error(), "ensure outbound trunk for telnyx") {
		t.Fatalf("expected an outbound trunk error, got %v", err)
	}
}
