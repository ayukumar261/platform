package outbound

import (
	// Standard Library
	"context"
	"fmt"

	// Internal
	"bridge/internal/clients"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// Constants
const (
	trunkName = "outbound"

	// TODO: Remove for PostgreSQL-backed phone numbers
	PhoneNumber = "+16692011081"
)

// Carriers
var carriers = []string{"telnyx", "twilio"}

// Setup makes sure LiveKit has an outbound trunk for each carrier.
//
// It is safe to call on every startup: it creates the trunks that are missing,
// and every existing trunk gets each declared field that differs from it.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - kamailioAddress: where LiveKit SIP sends calls, as "host:port"
//
// Returns:
//   - each carrier's trunk ID, keyed by carrier, such as "telnyx"
//   - an error if LiveKit cannot be reached or rejects a request
func Setup(ctx context.Context, sipClient *lksdk.SIPClient, kamailioAddress string) (map[string]string, error) {
	// Find or create the trunk that sends our calls through each carrier
	trunkIDs := make(map[string]string)
	for _, carrier := range carriers {
		declared := declaredTrunk(carrier, kamailioAddress)
		trunkID, err := ensureTrunk(ctx, sipClient, declared)
		if err != nil {
			return nil, fmt.Errorf("ensure outbound trunk for %s: %w", carrier, err)
		}
		trunkIDs[carrier] = trunkID
	}

	return trunkIDs, nil
}

// declaredTrunk returns the outbound trunk that the bridge wants LiveKit to
// have for one carrier.
//
// The trunk sends its calls to Kamailio with the carrier's name in the
// X-Carrier header, which tells Kamailio where to send them.
//
// Parameters:
//   - carrier: the carrier that the trunk places calls through
//   - kamailioAddress: where LiveKit SIP sends calls, as "host:port"
//
// Returns:
//   - the trunk named "outbound-<carrier>" that dials from PhoneNumber
func declaredTrunk(carrier, kamailioAddress string) *livekit.SIPOutboundTrunkInfo {
	return &livekit.SIPOutboundTrunkInfo{
		Name:    trunkName + "-" + carrier,
		Address: kamailioAddress,
		Numbers: []string{PhoneNumber},
		Headers: map[string]string{"X-Carrier": carrier},
	}
}

// ensureTrunk returns the ID of the declared outbound trunk, creating the
// trunk first if LiveKit has no trunk that it can give the declared state.
//
// The trunk is recognised by the name that declared carries, such as
// "outbound-telnyx". LiveKit cannot change a trunk's headers, so a trunk with
// other headers is replaced, which leaves a new trunk ID. Copies that carry the
// declared name are removed, including one that an earlier replacement left
// behind, so every restart ends with a single trunk per carrier.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - the trunk ID of the trunk that carries the declared state
//   - an error if LiveKit cannot be reached or rejects a request
func ensureTrunk(ctx context.Context, sipClient *lksdk.SIPClient, declared *livekit.SIPOutboundTrunkInfo) (string, error) {
	// Ask LiveKit for every outbound trunk
	existing, err := sipClient.ListSIPOutboundTrunk(ctx, &livekit.ListSIPOutboundTrunkRequest{})
	if err != nil {
		return "", err
	}

	// Collect every trunk that carries the declared name
	namedTrunks := trunksNamed(existing.Items, declared.Name)

	// Give the declared state to the first trunk that LiveKit can keep
	for _, trunk := range namedTrunks {
		replace, err := clients.ReconcileOutboundTrunk(ctx, sipClient, trunk, declared)
		if err != nil {
			return "", err
		}
		if replace {
			continue
		}

		if err := deleteTrunks(ctx, sipClient, namedTrunks, trunk.SipTrunkId); err != nil {
			return "", err
		}
		return trunk.SipTrunkId, nil
	}

	// Create the replacement before removing the trunk it replaces, so the
	// carrier keeps a trunk when the create fails
	created, err := createTrunk(ctx, sipClient, declared)
	if err != nil {
		return "", err
	}
	if err := deleteTrunks(ctx, sipClient, namedTrunks, created); err != nil {
		return "", err
	}
	return created, nil
}

// trunksNamed returns the trunks that carry the given name.
//
// Parameters:
//   - trunks: the trunks as LiveKit lists them
//   - name: the trunk name to keep, such as "outbound-telnyx"
//
// Returns:
//   - each trunk with that name, in the order LiveKit listed them
func trunksNamed(trunks []*livekit.SIPOutboundTrunkInfo, name string) []*livekit.SIPOutboundTrunkInfo {
	var named []*livekit.SIPOutboundTrunkInfo
	for _, trunk := range trunks {
		if trunk.Name == name {
			named = append(named, trunk)
		}
	}
	return named
}

// deleteTrunks removes every listed trunk except the one to keep.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - trunks: the trunks to consider
//   - keep: the ID of the trunk that stays in LiveKit
//
// Returns:
//   - nil when LiveKit has no other listed trunk
//   - an error if LiveKit cannot be reached or rejects a delete
func deleteTrunks(ctx context.Context, sipClient *lksdk.SIPClient, trunks []*livekit.SIPOutboundTrunkInfo, keep string) error {
	for _, trunk := range trunks {
		if trunk.SipTrunkId == keep {
			continue
		}
		if _, err := sipClient.DeleteSIPTrunk(ctx, &livekit.DeleteSIPTrunkRequest{SipTrunkId: trunk.SipTrunkId}); err != nil {
			return err
		}
	}
	return nil
}

// createTrunk returns the ID of a new trunk that sends calls to Kamailio.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - the ID that LiveKit gave the new trunk
//   - an error if LiveKit cannot be reached or rejects the request
func createTrunk(ctx context.Context, sipClient *lksdk.SIPClient, declared *livekit.SIPOutboundTrunkInfo) (string, error) {
	created, err := sipClient.CreateSIPOutboundTrunk(ctx, &livekit.CreateSIPOutboundTrunkRequest{
		Trunk: declared,
	})
	if err != nil {
		return "", err
	}
	return created.SipTrunkId, nil
}
