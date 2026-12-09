package inbound

import (
	// Standard Library
	"context"
	"fmt"

	// Internal
	"bridge/internal/reconcile"
	"bridge/internal/telephony"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// Constants
const (
	trunkName        = "inbound"
	dispatchRuleName = "inbound"

	// TODO: Remove for PostgreSQL-backed phone numbers
	phoneNumber = "+16692011081"

	// TODO: Delete when inbound calls choose their own agent
	AgentID = "agent_41pN1ypfNG7t3egkf9rLKq"
)

// Setup makes sure LiveKit accepts calls to phoneNumber and places each one
// in its own room.
//
// The steps are:
//  1. Find the inbound trunk, or create it if it is missing.
//  2. Give the trunk the declared name and phoneNumber.
//  3. Find the dispatch rule, or create it if it is missing.
//  4. Give the rule the trunk ID and telephony.RoomPrefix.
//
// The order matters because the dispatch rule refers to the trunk by its ID.
//
// Setup is safe to call on every startup.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//
// Returns:
//   - nil when both records have the declared state, whether found or created
//   - an error if LiveKit cannot be reached or rejects a request
func Setup(ctx context.Context, sipClient *lksdk.SIPClient) error {
	// Find or create the trunk that accepts our calls
	declared := declaredTrunk()
	trunkID, err := ensureTrunk(ctx, sipClient, declared)
	if err != nil {
		return fmt.Errorf("ensure inbound trunk: %w", err)
	}

	// Find or create the rule that gives each call a room
	if err := ensureDispatchRule(ctx, sipClient, declaredDispatchRule(trunkID)); err != nil {
		return fmt.Errorf("ensure dispatch rule: %w", err)
	}

	return nil
}

// declaredTrunk returns the inbound trunk that the bridge wants LiveKit to have.
//
// LiveKit refuses to create a trunk that would accept calls from anyone to any
// number, so the trunk is limited to calls dialled to phoneNumber.
//
// Returns:
//   - the trunk named "inbound" that accepts phoneNumber
func declaredTrunk() *livekit.SIPInboundTrunkInfo {
	return &livekit.SIPInboundTrunkInfo{
		Name:    trunkName,
		Numbers: []string{phoneNumber},
	}
}

// declaredDispatchRule returns the dispatch rule that the bridge wants LiveKit
// to have for the trunk with the given ID.
//
// The rule puts each call in a new room whose name starts with
// telephony.RoomPrefix, so two participants never end up in the same room and
// the webhook can tell which rooms carry calls.
//
// Parameters:
//   - trunkID: the ID of the trunk whose calls the rule applies to
//
// Returns:
//   - the rule named "inbound" that dispatches each call to its own room
func declaredDispatchRule(trunkID string) *livekit.SIPDispatchRuleInfo {
	return &livekit.SIPDispatchRuleInfo{
		Name:     dispatchRuleName,
		TrunkIds: []string{trunkID},
		Rule: &livekit.SIPDispatchRule{
			Rule: &livekit.SIPDispatchRule_DispatchRuleIndividual{
				DispatchRuleIndividual: &livekit.SIPDispatchRuleIndividual{
					RoomPrefix: telephony.RoomPrefix,
				},
			},
		},
	}
}

// ensureTrunk returns the ID of the declared inbound trunk, creating the trunk
// first if LiveKit does not have one yet.
//
// The trunk is recognised by the name that declared carries, "inbound". An
// existing trunk gets every declared field that differs from it.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - the trunk ID, whether the trunk was found or created
//   - an error if LiveKit cannot be reached or rejects a request
func ensureTrunk(ctx context.Context, sipClient *lksdk.SIPClient, declared *livekit.SIPInboundTrunkInfo) (string, error) {
	// Ask LiveKit for every inbound trunk
	existing, err := sipClient.ListSIPInboundTrunk(ctx, &livekit.ListSIPInboundTrunkRequest{})
	if err != nil {
		return "", err
	}

	// Give the declared state to the trunk if LiveKit already has it
	for _, trunk := range existing.Items {
		if trunk.Name != declared.Name {
			continue
		}

		if err := reconcile.InboundTrunk(ctx, sipClient, trunk, declared); err != nil {
			return "", err
		}
		return trunk.SipTrunkId, nil
	}

	// Create a trunk that accepts calls to the declared numbers
	created, err := sipClient.CreateSIPInboundTrunk(ctx, &livekit.CreateSIPInboundTrunkRequest{
		Trunk: declared,
	})
	if err != nil {
		return "", err
	}
	return created.SipTrunkId, nil
}

// ensureDispatchRule gives LiveKit the declared dispatch rule, creating the rule
// first if LiveKit does not have one yet.
//
// The rule is recognised by the name that declared carries, "inbound". An
// existing rule gets every declared field that differs from it, including the
// trunk IDs it dispatches and the room prefix it gives each room.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - declared: the rule the bridge wants LiveKit to have
//
// Returns:
//   - nil when the rule has every declared field, whether found or created
//   - an error if LiveKit cannot be reached or rejects a request
func ensureDispatchRule(ctx context.Context, sipClient *lksdk.SIPClient, declared *livekit.SIPDispatchRuleInfo) error {
	// Ask LiveKit for every dispatch rule
	existing, err := sipClient.ListSIPDispatchRule(ctx, &livekit.ListSIPDispatchRuleRequest{})
	if err != nil {
		return err
	}

	// Give the declared state to the rule if LiveKit already has it
	for _, rule := range existing.Items {
		if rule.Name != declared.Name {
			continue
		}

		return reconcile.DispatchRule(ctx, sipClient, rule, declared)
	}

	// Create a rule that puts each call in its own room
	_, err = sipClient.CreateSIPDispatchRule(ctx, &livekit.CreateSIPDispatchRuleRequest{
		DispatchRule: declared,
	})
	return err
}
