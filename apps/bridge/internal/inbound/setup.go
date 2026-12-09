package inbound

import (
	// Standard Library
	"context"
	"fmt"
	"slices"

	// Internal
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
//  1. Find inbound trunk, or create it if missing, and give it phoneNumber.
//  2. Find dispatch rule, or create it if missing, and give it telephony.RoomPrefix.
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
//   - nil when both records exist and the trunk has phoneNumber
//   - an error if LiveKit cannot be reached or rejects a request
func Setup(ctx context.Context, sipClient *lksdk.SIPClient) error {
	// Find or create the trunk that accepts our calls
	trunkID, err := ensureTrunk(ctx, sipClient)
	if err != nil {
		return fmt.Errorf("ensure inbound trunk: %w", err)
	}

	// Find or create the rule that gives each call a room
	if err := ensureDispatchRule(ctx, sipClient, trunkID); err != nil {
		return fmt.Errorf("ensure dispatch rule: %w", err)
	}

	return nil
}

// ensureTrunk returns the ID of the inbound trunk, creating the trunk first if
// LiveKit does not have one yet.
//
// The trunk is recognised by its name, "inbound". LiveKit refuses to create a
// trunk that would accept calls from anyone to any number, so ours is limited
// to calls dialled to phoneNumber. An existing trunk gets phoneNumber too.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//
// Returns:
//   - the trunk ID, whether the trunk was found or created
//   - an error if LiveKit cannot be reached or rejects a request
func ensureTrunk(ctx context.Context, sipClient *lksdk.SIPClient) (string, error) {
	// Ask LiveKit for every inbound trunk
	existing, err := sipClient.ListSIPInboundTrunk(ctx, &livekit.ListSIPInboundTrunkRequest{})
	if err != nil {
		return "", err
	}

	// Reuse the trunk if it already exists, and give it our number
	for _, trunk := range existing.Items {
		if trunk.Name != trunkName {
			continue
		}

		if !slices.Equal(trunk.Numbers, []string{phoneNumber}) {
			_, err := sipClient.UpdateSIPInboundTrunk(ctx, &livekit.UpdateSIPInboundTrunkRequest{
				SipTrunkId: trunk.SipTrunkId,
				Action: &livekit.UpdateSIPInboundTrunkRequest_Update{
					Update: &livekit.SIPInboundTrunkUpdate{
						Numbers: &livekit.ListUpdate{Set: []string{phoneNumber}},
					},
				},
			})
			if err != nil {
				return "", err
			}
		}
		return trunk.SipTrunkId, nil
	}

	// Create a trunk that accepts calls to our number
	created, err := sipClient.CreateSIPInboundTrunk(ctx, &livekit.CreateSIPInboundTrunkRequest{
		Trunk: &livekit.SIPInboundTrunkInfo{
			Name:    trunkName,
			Numbers: []string{phoneNumber},
		},
	})
	if err != nil {
		return "", err
	}
	return created.SipTrunkId, nil
}

// ensureDispatchRule makes sure LiveKit has a dispatch rule for the trunk with
// the given ID.
//
// The rule is recognised by its name, "inbound". It puts each call in a new
// room whose name starts with telephony.RoomPrefix, so two participants never
// end up in the same room and the webhook can tell which rooms carry calls.
// An existing rule with another prefix gets the new one.
//
// Parameters:
//   - ctx: stops the requests early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - trunkID: the ID of the trunk whose calls the rule applies to
//
// Returns:
//   - nil when the rule exists with telephony.RoomPrefix
//   - an error if the rule shares rooms between calls, or LiveKit rejects a request
func ensureDispatchRule(ctx context.Context, sipClient *lksdk.SIPClient, trunkID string) error {
	// Ask LiveKit for every dispatch rule
	existing, err := sipClient.ListSIPDispatchRule(ctx, &livekit.ListSIPDispatchRuleRequest{})
	if err != nil {
		return err
	}

	// Give the existing rule the room prefix, if it needs it
	for _, rule := range existing.Items {
		if rule.Name != dispatchRuleName {
			continue
		}
		individual := rule.Rule.GetDispatchRuleIndividual()
		if individual == nil {
			return fmt.Errorf("dispatch rule %q must put each call in its own room", rule.Name)
		}
		if individual.RoomPrefix == telephony.RoomPrefix {
			return nil
		}
		individual.RoomPrefix = telephony.RoomPrefix
		_, err := sipClient.UpdateSIPDispatchRule(ctx, &livekit.UpdateSIPDispatchRuleRequest{
			SipDispatchRuleId: rule.SipDispatchRuleId,
			Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
				Update: &livekit.SIPDispatchRuleUpdate{Rule: rule.Rule},
			},
		})
		return err
	}

	// Create a rule that puts each call in its own room
	_, err = sipClient.CreateSIPDispatchRule(ctx, &livekit.CreateSIPDispatchRuleRequest{
		DispatchRule: &livekit.SIPDispatchRuleInfo{
			Name:     dispatchRuleName,
			TrunkIds: []string{trunkID},
			Rule: &livekit.SIPDispatchRule{
				Rule: &livekit.SIPDispatchRule_DispatchRuleIndividual{
					DispatchRuleIndividual: &livekit.SIPDispatchRuleIndividual{
						RoomPrefix: telephony.RoomPrefix,
					},
				},
			},
		},
	})
	return err
}
