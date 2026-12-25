package outbound

import (
	// Standard Library
	"io"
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
const testKamailioAddress = "kamailio:5070"

type fakeLiveKit struct {
	t      *testing.T
	trunks []*livekit.SIPOutboundTrunkInfo
	calls  []string
}

// ServeHTTP answers the SIP API requests that Setup makes, like LiveKit does.
//
// It records each method in calls, and returns 404 for any other method or an
// unknown trunk.
//
// Parameters:
//   - w: receives the encoded response
//   - r: the SIP API request
func (f *fakeLiveKit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method := strings.TrimPrefix(r.URL.Path, "/twirp/livekit.SIP/")
	f.calls = append(f.calls, method)

	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var response proto.Message

	// List the saved trunks
	if method == "ListSIPOutboundTrunk" {
		response = &livekit.ListSIPOutboundTrunkResponse{Items: f.trunks}
	}

	// Save a new trunk
	if method == "CreateSIPOutboundTrunk" {
		request := &livekit.CreateSIPOutboundTrunkRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			f.t.Error(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		request.Trunk.SipTrunkId = "ST_" + request.Trunk.Name
		// Give a replacement trunk its own ID, as LiveKit does
		if slices.ContainsFunc(f.trunks, func(trunk *livekit.SIPOutboundTrunkInfo) bool {
			return trunk.SipTrunkId == request.Trunk.SipTrunkId
		}) {
			request.Trunk.SipTrunkId += "-2"
		}
		f.trunks = append(f.trunks, request.Trunk)
		response = request.Trunk
	}

	// Change a saved trunk's address or phone numbers
	if method == "UpdateSIPOutboundTrunk" {
		request := &livekit.UpdateSIPOutboundTrunkRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			f.t.Error(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		index := slices.IndexFunc(f.trunks, func(trunk *livekit.SIPOutboundTrunkInfo) bool {
			return trunk.SipTrunkId == request.SipTrunkId
		})
		if index < 0 {
			http.NotFound(w, r)
			return
		}
		update := request.GetUpdate()
		if update.Address != nil {
			f.trunks[index].Address = update.GetAddress()
		}
		if update.Numbers != nil {
			f.trunks[index].Numbers = update.Numbers.Set
		}
		response = f.trunks[index]
	}

	// Delete a saved trunk
	if method == "DeleteSIPTrunk" {
		request := &livekit.DeleteSIPTrunkRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			f.t.Error(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		index := slices.IndexFunc(f.trunks, func(trunk *livekit.SIPOutboundTrunkInfo) bool {
			return trunk.SipTrunkId == request.SipTrunkId
		})
		if index < 0 {
			http.NotFound(w, r)
			return
		}
		response = &livekit.SIPTrunkInfo{SipTrunkId: f.trunks[index].SipTrunkId}
		f.trunks = slices.Delete(f.trunks, index, index+1)
	}

	// Reject any other method
	if response == nil {
		http.NotFound(w, r)
		return
	}

	encoded, err := proto.Marshal(response)
	if err != nil {
		f.t.Error(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/protobuf")
	if _, err := w.Write(encoded); err != nil {
		f.t.Errorf("write response: %v", err)
	}
}

// existingTrunks returns a trunk for every carrier with the given address.
//
// Parameters:
//   - address: the Kamailio address on each trunk
//
// Returns:
//   - one trunk per carrier, as LiveKit lists them
func existingTrunks(address string) []*livekit.SIPOutboundTrunkInfo {
	var trunks []*livekit.SIPOutboundTrunkInfo
	for _, carrier := range carriers {
		trunks = append(trunks, &livekit.SIPOutboundTrunkInfo{
			SipTrunkId: "ST_" + trunkName + "-" + carrier,
			Name:       trunkName + "-" + carrier,
			Address:    address,
			Numbers:    []string{PhoneNumber},
			Headers:    map[string]string{"X-Carrier": carrier},
		})
	}
	return trunks
}

// setup runs Setup against fake with testKamailioAddress.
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
	fake.t = t
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	sipClient := lksdk.NewSIPClient(server.URL, "test-api-key", "test-api-secret")
	return Setup(t.Context(), sipClient, testKamailioAddress)
}

func TestSetupCreatesTrunks(t *testing.T) {
	fake := &fakeLiveKit{}
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	if len(fake.trunks) != len(carriers) {
		t.Fatalf("expected %d trunks, got %d", len(carriers), len(fake.trunks))
	}
	for index, carrier := range carriers {
		trunk := fake.trunks[index]
		if trunk.Name != trunkName+"-"+carrier || trunk.Address != testKamailioAddress || !slices.Equal(trunk.Numbers, []string{PhoneNumber}) {
			t.Errorf("unexpected trunk: %v", trunk)
		}
		if !maps.Equal(trunk.Headers, map[string]string{"X-Carrier": carrier}) {
			t.Errorf("unexpected headers for %s: %v", carrier, trunk.Headers)
		}
	}

	expectedTrunkIDs := map[string]string{
		"telnyx": "ST_outbound-telnyx",
		"twilio": "ST_outbound-twilio",
	}
	if !maps.Equal(trunkIDs, expectedTrunkIDs) {
		t.Errorf("expected trunk IDs %v, got %v", expectedTrunkIDs, trunkIDs)
	}
}

func TestSetupKeepsExistingTrunks(t *testing.T) {
	fake := &fakeLiveKit{trunks: existingTrunks(testKamailioAddress)}
	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{"ListSIPOutboundTrunk", "ListSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}

	expectedTrunkIDs := map[string]string{
		"telnyx": "ST_outbound-telnyx",
		"twilio": "ST_outbound-twilio",
	}
	if !maps.Equal(trunkIDs, expectedTrunkIDs) {
		t.Errorf("expected trunk IDs %v, got %v", expectedTrunkIDs, trunkIDs)
	}
}

func TestSetupUpdatesTrunkAddresses(t *testing.T) {
	fake := &fakeLiveKit{trunks: existingTrunks("kamailio:5060")}
	if _, err := setup(t, fake); err != nil {
		t.Fatal(err)
	}

	expected := []string{"ListSIPOutboundTrunk", "UpdateSIPOutboundTrunk", "ListSIPOutboundTrunk", "UpdateSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}
	for _, trunk := range fake.trunks {
		if trunk.Address != testKamailioAddress {
			t.Errorf("expected address %q for %s, got %q", testKamailioAddress, trunk.Name, trunk.Address)
		}
	}
}

func TestSetupReplacesOldTrunkNumber(t *testing.T) {
	fake := &fakeLiveKit{trunks: existingTrunks(testKamailioAddress)}
	for _, trunk := range fake.trunks {
		trunk.Numbers = []string{"+17627013110"}
	}

	if _, err := setup(t, fake); err != nil {
		t.Fatal(err)
	}

	expected := []string{"ListSIPOutboundTrunk", "UpdateSIPOutboundTrunk", "ListSIPOutboundTrunk", "UpdateSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Errorf("expected calls %v, got %v", expected, fake.calls)
	}
	for _, trunk := range fake.trunks {
		if !slices.Equal(trunk.Numbers, []string{PhoneNumber}) {
			t.Errorf("expected number %q for %s, got %v", PhoneNumber, trunk.Name, trunk.Numbers)
		}
		if trunk.Address != testKamailioAddress {
			t.Errorf("expected address %q for %s, got %q", testKamailioAddress, trunk.Name, trunk.Address)
		}
	}
}

func TestSetupRecreatesTrunkWithoutCarrierHeader(t *testing.T) {
	trunks := existingTrunks(testKamailioAddress)
	// A carrier trunk that was created before the X-Carrier header existed
	trunks[0].Headers = nil
	fake := &fakeLiveKit{trunks: trunks}

	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{"ListSIPOutboundTrunk", "CreateSIPOutboundTrunk", "DeleteSIPTrunk", "ListSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Fatalf("expected calls %v, got %v", expected, fake.calls)
	}
	if len(fake.trunks) != len(carriers) {
		t.Fatalf("expected %d trunks, got %d", len(carriers), len(fake.trunks))
	}
	// The recreated trunk replaces the one that lacked the header
	if trunkIDs[carriers[0]] != "ST_"+trunkName+"-"+carriers[0]+"-2" {
		t.Errorf("expected the new trunk ID, got %q", trunkIDs[carriers[0]])
	}
	for _, carrier := range carriers {
		index := slices.IndexFunc(fake.trunks, func(trunk *livekit.SIPOutboundTrunkInfo) bool {
			return trunk.Name == trunkName+"-"+carrier
		})
		if index < 0 {
			t.Fatalf("expected a trunk for %s, got %v", carrier, fake.trunks)
		}
		if !maps.Equal(fake.trunks[index].Headers, map[string]string{"X-Carrier": carrier}) {
			t.Errorf("unexpected headers for %s: %v", carrier, fake.trunks[index].Headers)
		}
	}
}

func TestSetupRemovesTrunkLeftByAnEarlierReplacement(t *testing.T) {
	trunks := existingTrunks(testKamailioAddress)
	leftover := &livekit.SIPOutboundTrunkInfo{
		SipTrunkId: "ST_" + trunkName + "-" + carriers[0] + "-old",
		Name:       trunkName + "-" + carriers[0],
		Address:    testKamailioAddress,
		Numbers:    []string{PhoneNumber},
	}
	fake := &fakeLiveKit{trunks: append([]*livekit.SIPOutboundTrunkInfo{leftover}, trunks...)}

	trunkIDs, err := setup(t, fake)
	if err != nil {
		t.Fatal(err)
	}

	expected := []string{"ListSIPOutboundTrunk", "DeleteSIPTrunk", "ListSIPOutboundTrunk"}
	if !slices.Equal(fake.calls, expected) {
		t.Fatalf("expected calls %v, got %v", expected, fake.calls)
	}
	if len(fake.trunks) != len(carriers) {
		t.Fatalf("expected %d trunks, got %d", len(carriers), len(fake.trunks))
	}
	if trunkIDs[carriers[0]] != "ST_"+trunkName+"-"+carriers[0] {
		t.Errorf("expected the trunk that already matches, got %q", trunkIDs[carriers[0]])
	}
}

func TestSetupReportsFailingStep(t *testing.T) {
	// Close the server first, so that the very first request fails
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	sipClient := lksdk.NewSIPClient(server.URL, "test-api-key", "test-api-secret")
	_, err := Setup(t.Context(), sipClient, testKamailioAddress)
	if err == nil || !strings.Contains(err.Error(), "ensure outbound trunk for telnyx") {
		t.Fatalf("expected an outbound trunk error, got %v", err)
	}
}
