package reconcile

import (
	// Standard Library
	"io"
	"net/http"
	"net/http/httptest"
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
	testTrunkID = "ST_test"
	testRuleID  = "SDR_test"
	testNumber  = "+15550000001"
	newNumber   = "+15550000002"
	testAddress = "kamailio:5060"
)

type fakeLiveKit struct {
	t        *testing.T
	rejects  bool
	requests []proto.Message
}

// ServeHTTP records each update request, and answers it like LiveKit does.
//
// It fails every update when rejects is set, and returns 404 for any other
// method.
//
// Parameters:
//   - w: receives the encoded response
//   - r: the SIP API request
func (f *fakeLiveKit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Error(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Pick the request and reply for each update
	method := strings.TrimPrefix(r.URL.Path, "/twirp/livekit.SIP/")
	var request, response proto.Message

	// Handle an inbound trunk update
	if method == "UpdateSIPInboundTrunk" {
		request, response = &livekit.UpdateSIPInboundTrunkRequest{}, &livekit.SIPInboundTrunkInfo{}
	}

	// Handle an outbound trunk update
	if method == "UpdateSIPOutboundTrunk" {
		request, response = &livekit.UpdateSIPOutboundTrunkRequest{}, &livekit.SIPOutboundTrunkInfo{}
	}

	// Handle a dispatch rule update
	if method == "UpdateSIPDispatchRule" {
		request, response = &livekit.UpdateSIPDispatchRuleRequest{}, &livekit.SIPDispatchRuleInfo{}
	}

	// Reject any other method
	if request == nil {
		http.NotFound(w, r)
		return
	}

	// Record the request
	if err := proto.Unmarshal(body, request); err != nil {
		f.t.Error(err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	f.requests = append(f.requests, request)

	// Reject the update, as LiveKit does with a Twirp error
	if f.rejects {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		if _, err := io.WriteString(w, `{"code":"invalid_argument","msg":"test error"}`); err != nil {
			f.t.Errorf("write error response: %v", err)
		}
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

// testClient returns a SIP client that sends every request to fake.
//
// Parameters:
//   - t: closes the server when the test ends
//   - fake: answers the SIP API requests
//
// Returns:
//   - a client that never contacts LiveKit
func testClient(t *testing.T, fake *fakeLiveKit) *lksdk.SIPClient {
	t.Helper()
	fake.t = t
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	return lksdk.NewSIPClient(server.URL, "test-api-key", "test-api-secret")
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
//   - address: where the trunk sends calls, as "host:port"
//   - carrier: the carrier named in the X-Carrier header
//
// Returns:
//   - the trunk named "outbound-<carrier>" with testTrunkID
func outboundTrunk(address, carrier string) *livekit.SIPOutboundTrunkInfo {
	return &livekit.SIPOutboundTrunkInfo{
		SipTrunkId: testTrunkID,
		Name:       "outbound-" + carrier,
		Address:    address,
		Numbers:    []string{testNumber},
		Headers:    map[string]string{"X-Carrier": carrier},
	}
}

// dispatchRule returns a dispatch rule as LiveKit lists it.
//
// Parameters:
//   - prefix: the room prefix that the rule gives each call's room
//   - trunkIDs: the trunks whose calls the rule applies to
//
// Returns:
//   - the rule named "inbound" with testRuleID, which puts each call in its own room
func dispatchRule(prefix string, trunkIDs ...string) *livekit.SIPDispatchRuleInfo {
	return &livekit.SIPDispatchRuleInfo{
		SipDispatchRuleId: testRuleID,
		Name:              "inbound",
		TrunkIds:          trunkIDs,
		Rule: &livekit.SIPDispatchRule{
			Rule: &livekit.SIPDispatchRule_DispatchRuleIndividual{
				DispatchRuleIndividual: &livekit.SIPDispatchRuleIndividual{RoomPrefix: prefix},
			},
		},
	}
}

func TestInboundTrunkSendsNothingWhenItMatches(t *testing.T) {
	fake := &fakeLiveKit{}
	if err := InboundTrunk(t.Context(), testClient(t, fake), inboundTrunk(testNumber), inboundTrunk(testNumber)); err != nil {
		t.Fatal(err)
	}

	if len(fake.requests) != 0 {
		t.Errorf("expected no update, got %v", fake.requests)
	}
}

func TestInboundTrunkSendsOnlyChangedFields(t *testing.T) {
	fake := &fakeLiveKit{}
	if err := InboundTrunk(t.Context(), testClient(t, fake), inboundTrunk(testNumber), inboundTrunk(newNumber)); err != nil {
		t.Fatal(err)
	}

	want := &livekit.UpdateSIPInboundTrunkRequest{
		SipTrunkId: testTrunkID,
		Action: &livekit.UpdateSIPInboundTrunkRequest_Update{
			Update: &livekit.SIPInboundTrunkUpdate{Numbers: &livekit.ListUpdate{Set: []string{newNumber}}},
		},
	}
	if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) {
		t.Errorf("expected only the new number, got %v", fake.requests)
	}
}

func TestInboundTrunkReportsRejectedUpdate(t *testing.T) {
	fake := &fakeLiveKit{rejects: true}
	if err := InboundTrunk(t.Context(), testClient(t, fake), inboundTrunk(testNumber), inboundTrunk(newNumber)); err == nil {
		t.Fatal("expected the rejected update to fail")
	}
}

func TestOutboundTrunkSendsNothingWhenItMatches(t *testing.T) {
	fake := &fakeLiveKit{}
	replace, err := OutboundTrunk(t.Context(), testClient(t, fake), outboundTrunk(testAddress, "twilio"), outboundTrunk(testAddress, "twilio"))
	if err != nil {
		t.Fatal(err)
	}

	if replace || len(fake.requests) != 0 {
		t.Errorf("expected no update or replacement, got replace=%v and %v", replace, fake.requests)
	}
}

func TestOutboundTrunkSendsOnlyChangedFields(t *testing.T) {
	fake := &fakeLiveKit{}
	replace, err := OutboundTrunk(t.Context(), testClient(t, fake), outboundTrunk("old:5060", "twilio"), outboundTrunk(testAddress, "twilio"))
	if err != nil {
		t.Fatal(err)
	}

	address := testAddress
	want := &livekit.UpdateSIPOutboundTrunkRequest{
		SipTrunkId: testTrunkID,
		Action: &livekit.UpdateSIPOutboundTrunkRequest_Update{
			Update: &livekit.SIPOutboundTrunkUpdate{Address: &address},
		},
	}
	if replace || len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) {
		t.Errorf("expected only the new address, got replace=%v and %v", replace, fake.requests)
	}
}

func TestOutboundTrunkAsksToReplaceWhenHeadersDiffer(t *testing.T) {
	fake := &fakeLiveKit{}
	// Drop the carrier header, which LiveKit can't change
	live := outboundTrunk("old:5060", "twilio")
	live.Headers = nil
	replace, err := OutboundTrunk(t.Context(), testClient(t, fake), live, outboundTrunk(testAddress, "twilio"))
	if err != nil {
		t.Fatal(err)
	}

	if !replace || len(fake.requests) != 0 {
		t.Errorf("expected a replacement and no update, got replace=%v and %v", replace, fake.requests)
	}
}

func TestDispatchRuleSendsNothingWhenItMatches(t *testing.T) {
	fake := &fakeLiveKit{}
	if err := DispatchRule(t.Context(), testClient(t, fake), dispatchRule("call", testTrunkID), dispatchRule("call", testTrunkID)); err != nil {
		t.Fatal(err)
	}

	if len(fake.requests) != 0 {
		t.Errorf("expected no update, got %v", fake.requests)
	}
}

func TestDispatchRuleSendsOnlyChangedFields(t *testing.T) {
	fake := &fakeLiveKit{}
	// Leave the live rule without trunk IDs
	declared := dispatchRule("call", testTrunkID)
	if err := DispatchRule(t.Context(), testClient(t, fake), dispatchRule("call"), declared); err != nil {
		t.Fatal(err)
	}

	want := &livekit.UpdateSIPDispatchRuleRequest{
		SipDispatchRuleId: testRuleID,
		Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
			Update: &livekit.SIPDispatchRuleUpdate{TrunkIds: &livekit.ListUpdate{Set: []string{testTrunkID}}},
		},
	}
	if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) {
		t.Errorf("expected only the trunk IDs, got %v", fake.requests)
	}
}

func TestDispatchRuleReplacesOldRoomPrefix(t *testing.T) {
	fake := &fakeLiveKit{}
	declared := dispatchRule("call", testTrunkID)
	if err := DispatchRule(t.Context(), testClient(t, fake), dispatchRule("old", testTrunkID), declared); err != nil {
		t.Fatal(err)
	}

	want := &livekit.UpdateSIPDispatchRuleRequest{
		SipDispatchRuleId: testRuleID,
		Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
			Update: &livekit.SIPDispatchRuleUpdate{Rule: declared.Rule},
		},
	}
	if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) {
		t.Errorf("expected only the new room prefix, got %v", fake.requests)
	}
}

func TestDispatchRuleRestoresRandomRoomNames(t *testing.T) {
	fake := &fakeLiveKit{}

	// Name rooms without a random suffix, so calls from one number share a room
	live := dispatchRule("call", testTrunkID)
	live.Rule.GetDispatchRuleIndividual().NoRandomness = true
	declared := dispatchRule("call", testTrunkID)
	if err := DispatchRule(t.Context(), testClient(t, fake), live, declared); err != nil {
		t.Fatal(err)
	}

	want := &livekit.UpdateSIPDispatchRuleRequest{
		SipDispatchRuleId: testRuleID,
		Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
			Update: &livekit.SIPDispatchRuleUpdate{Rule: declared.Rule},
		},
	}
	if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) {
		t.Errorf("expected a rule with random room names, got %v", fake.requests)
	}
}

func TestDispatchRuleReplacesRuleThatSharesRooms(t *testing.T) {
	fake := &fakeLiveKit{}
	// Put every call in one shared room
	live := dispatchRule("call", testTrunkID)
	live.Rule = &livekit.SIPDispatchRule{
		Rule: &livekit.SIPDispatchRule_DispatchRuleDirect{
			DispatchRuleDirect: &livekit.SIPDispatchRuleDirect{RoomName: "shared"},
		},
	}
	declared := dispatchRule("call", testTrunkID)
	if err := DispatchRule(t.Context(), testClient(t, fake), live, declared); err != nil {
		t.Fatal(err)
	}

	want := &livekit.UpdateSIPDispatchRuleRequest{
		SipDispatchRuleId: testRuleID,
		Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
			Update: &livekit.SIPDispatchRuleUpdate{Rule: declared.Rule},
		},
	}
	if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) {
		t.Errorf("expected a rule that gives each call its own room, got %v", fake.requests)
	}
}
