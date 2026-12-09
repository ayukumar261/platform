package clients

import (
	// Standard Library
	"context"
	"maps"
	"slices"

	// LiveKit
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

// ReconcileInboundTrunk gives the LiveKit inbound trunk live the state that
// declared holds, and sends nothing when LiveKit already has it.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - live: the trunk as LiveKit lists it
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - nil when the trunk already matches declared, or LiveKit accepted the update
//   - an error if LiveKit rejects the update
func ReconcileInboundTrunk(ctx context.Context, sipClient *lksdk.SIPClient, live, declared *livekit.SIPInboundTrunkInfo) error {
	return reconcile(ctx, live, declared, inboundTrunkUpdate, func(ctx context.Context, update *livekit.SIPInboundTrunkUpdate) error {
		_, err := sipClient.UpdateSIPInboundTrunk(ctx, &livekit.UpdateSIPInboundTrunkRequest{
			SipTrunkId: live.SipTrunkId,
			Action: &livekit.UpdateSIPInboundTrunkRequest_Update{
				Update: update,
			},
		})
		return err
	})
}

// ReconcileOutboundTrunk gives the LiveKit outbound trunk live the state that
// declared holds, and reports when the caller must replace the trunk instead.
//
// LiveKit cannot change a trunk's SIP headers, so a trunk that carries other
// headers than declared must be deleted and created again by the caller.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - live: the trunk as LiveKit lists it
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - true when the caller must replace the trunk, and false after an update or a match
//   - an error if LiveKit rejects the update
func ReconcileOutboundTrunk(ctx context.Context, sipClient *lksdk.SIPClient, live, declared *livekit.SIPOutboundTrunkInfo) (bool, error) {
	// Ask the caller to replace a trunk whose headers LiveKit cannot change
	if !maps.Equal(live.Headers, declared.Headers) {
		return true, nil
	}

	err := reconcile(ctx, live, declared, outboundTrunkUpdate, func(ctx context.Context, update *livekit.SIPOutboundTrunkUpdate) error {
		_, err := sipClient.UpdateSIPOutboundTrunk(ctx, &livekit.UpdateSIPOutboundTrunkRequest{
			SipTrunkId: live.SipTrunkId,
			Action: &livekit.UpdateSIPOutboundTrunkRequest_Update{
				Update: update,
			},
		})
		return err
	})
	return false, err
}

// ReconcileDispatchRule gives the LiveKit dispatch rule live the state that
// declared holds, and sends nothing when LiveKit already has it.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - sipClient: the client used to talk to the LiveKit SIP API
//   - live: the rule as LiveKit lists it
//   - declared: the rule the bridge wants LiveKit to have
//
// Returns:
//   - nil when the rule already matches declared, or LiveKit accepted the update
//   - an error if LiveKit rejects the update
func ReconcileDispatchRule(ctx context.Context, sipClient *lksdk.SIPClient, live, declared *livekit.SIPDispatchRuleInfo) error {
	return reconcile(ctx, live, declared, dispatchRuleUpdate, func(ctx context.Context, update *livekit.SIPDispatchRuleUpdate) error {
		_, err := sipClient.UpdateSIPDispatchRule(ctx, &livekit.UpdateSIPDispatchRuleRequest{
			SipDispatchRuleId: live.SipDispatchRuleId,
			Action: &livekit.UpdateSIPDispatchRuleRequest_Update{
				Update: update,
			},
		})
		return err
	})
}

// reconcile sends LiveKit one update that makes live match declared, and sends
// nothing at all when live already matches.
//
// Parameters:
//   - ctx: stops the request early if it is cancelled or times out
//   - live: the object as LiveKit lists it
//   - declared: the object the bridge wants LiveKit to have
//   - differences: returns the update for declared against live, and whether they differ
//   - send: sends the update to LiveKit
//
// Returns:
//   - nil when live already matches declared, or LiveKit accepted the update
//   - the error from send when LiveKit rejects the update
func reconcile[L any, U any](
	ctx context.Context,
	live, declared L,
	differences func(live, declared L) (U, bool),
	send func(ctx context.Context, update U) error,
) error {
	update, differs := differences(live, declared)
	if !differs {
		return nil
	}
	return send(ctx, update)
}

// inboundTrunkUpdate returns the fields in which live differs from declared.
//
// Parameters:
//   - live: the trunk as LiveKit lists it
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - the update that carries only the declared fields that differ
//   - whether any declared field differs
func inboundTrunkUpdate(live, declared *livekit.SIPInboundTrunkInfo) (*livekit.SIPInboundTrunkUpdate, bool) {
	update := &livekit.SIPInboundTrunkUpdate{}
	differs := false

	if live.Name != declared.Name {
		update.Name = &declared.Name
		differs = true
	}
	if !slices.Equal(live.Numbers, declared.Numbers) {
		update.Numbers = &livekit.ListUpdate{Set: declared.Numbers}
		differs = true
	}

	return update, differs
}

// outboundTrunkUpdate returns the fields in which live differs from declared,
// leaving out the headers that LiveKit cannot change.
//
// Parameters:
//   - live: the trunk as LiveKit lists it
//   - declared: the trunk the bridge wants LiveKit to have
//
// Returns:
//   - the update that carries only the declared fields that differ
//   - whether any declared field differs
func outboundTrunkUpdate(live, declared *livekit.SIPOutboundTrunkInfo) (*livekit.SIPOutboundTrunkUpdate, bool) {
	update := &livekit.SIPOutboundTrunkUpdate{}
	differs := false

	if live.Name != declared.Name {
		update.Name = &declared.Name
		differs = true
	}
	if live.Address != declared.Address {
		update.Address = &declared.Address
		differs = true
	}
	if !slices.Equal(live.Numbers, declared.Numbers) {
		update.Numbers = &livekit.ListUpdate{Set: declared.Numbers}
		differs = true
	}

	return update, differs
}

// dispatchRuleUpdate returns the fields in which live differs from declared.
//
// Parameters:
//   - live: the rule as LiveKit lists it
//   - declared: the rule the bridge wants LiveKit to have
//
// Returns:
//   - the update that carries only the declared fields that differ
//   - whether any declared field differs
func dispatchRuleUpdate(live, declared *livekit.SIPDispatchRuleInfo) (*livekit.SIPDispatchRuleUpdate, bool) {
	update := &livekit.SIPDispatchRuleUpdate{}
	differs := false

	if live.Name != declared.Name {
		update.Name = &declared.Name
		differs = true
	}
	if !slices.Equal(live.TrunkIds, declared.TrunkIds) {
		update.TrunkIds = &livekit.ListUpdate{Set: declared.TrunkIds}
		differs = true
	}
	if !sameRoomRule(live.Rule, declared.Rule) {
		update.Rule = declared.Rule
		differs = true
	}

	return update, differs
}

// sameRoomRule reports whether live gives each call the room that declared names.
//
// Parameters:
//   - live: the rule that LiveKit has
//   - declared: the rule the bridge wants LiveKit to have
//
// Returns:
//   - true when both rules put each call in its own room under the same prefix
func sameRoomRule(live, declared *livekit.SIPDispatchRule) bool {
	liveIndividual := live.GetDispatchRuleIndividual()
	declaredIndividual := declared.GetDispatchRuleIndividual()
	if liveIndividual == nil || declaredIndividual == nil {
		return liveIndividual == nil && declaredIndividual == nil
	}
	return liveIndividual.RoomPrefix == declaredIndividual.RoomPrefix
}
