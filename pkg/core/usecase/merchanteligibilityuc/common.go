package merchanteligibilityuc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	// decisionPolicyID identifies merchant eligibility Decisions.
	decisionPolicyID = "merchant-eligibility"

	// decisionPolicyVersion is the eligibility rule version.
	decisionPolicyVersion = "v1"

	// fingerprintVersion namespaces the idempotency fingerprint material.
	fingerprintVersion = "merchant-eligibility:v1:"

	// maxCatalogPlans bounds the financing catalog listing.
	maxCatalogPlans = 100
)

// actionSpec maps an administrator action to its status change and Decision.
type actionSpec struct {
	status          model.EligibilityStatus
	outcome         model.DecisionOutcome
	financingReason string
	channelReason   string
}

// spec returns the specification of the action.
func (a Action) spec() (actionSpec, bool) {
	switch a {
	case ApproveAction:
		return actionSpec{
			status:          model.ApprovedEligibilityStatus,
			outcome:         model.ApprovedDecisionOutcome,
			financingReason: model.MerchantFinancingEligibilityApprovedDecisionReason,
			channelReason:   model.MerchantChannelEligibilityApprovedDecisionReason,
		}, true

	case RejectAction:
		return actionSpec{
			status:          model.RejectedEligibilityStatus,
			outcome:         model.DeniedDecisionOutcome,
			financingReason: model.MerchantFinancingEligibilityRejectedDecisionReason,
			channelReason:   model.MerchantChannelEligibilityRejectedDecisionReason,
		}, true

	case SuspendAction:
		return actionSpec{
			status:          model.SuspendedEligibilityStatus,
			outcome:         model.DeniedDecisionOutcome,
			financingReason: model.MerchantFinancingEligibilitySuspendedDecisionReason,
			channelReason:   model.MerchantChannelEligibilitySuspendedDecisionReason,
		}, true

	case RevokeAction:
		return actionSpec{
			status:          model.RevokedEligibilityStatus,
			outcome:         model.DeniedDecisionOutcome,
			financingReason: model.MerchantFinancingEligibilityRevokedDecisionReason,
			channelReason:   model.MerchantChannelEligibilityRevokedDecisionReason,
		}, true

	default:
		return actionSpec{}, false
	}
}

// commandIdentity is the validated identity of an idempotent decision.
type commandIdentity struct {
	key         string
	fingerprint string
	reasons     []string
}

// identity builds and validates the idempotency identity of a decision.
func (uc *UseCase) identity(
	op string,
	kind string,
	action Action,
	target string,
	commandID uuid.UUID,
	reasonCodes []string,
) (commandIdentity, error) {
	if commandID == uuid.Nil {
		return commandIdentity{}, cerr.InvalidArgument(fmt.Errorf("%s: command id is required", op))
	}

	err := model.ValidateDecisionReasonCodes(reasonCodes)
	if err != nil {
		return commandIdentity{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	reasons := slices.Clone(reasonCodes)
	slices.Sort(reasons)

	value, err := uc.fingerprintHasher.Hash(
		fingerprintVersion + kind + "|" + string(action) + "|" + target + "|" + strings.Join(reasons, ","),
	)
	if err != nil {
		return commandIdentity{}, fmt.Errorf("%s: hash fingerprint: %w", op, err)
	}

	err = value.Validate()
	if err != nil {
		return commandIdentity{}, fmt.Errorf("%s: validate fingerprint: %w", op, err)
	}

	return commandIdentity{
		key:         "merchant-eligibility:" + kind + ":" + string(action) + ":" + target + ":" + commandID.String(),
		fingerprint: value.String(),
		reasons:     reasons,
	}, nil
}

// idempotencyConflict reports a command id reused with different inputs.
func idempotencyConflict(cause error) error {
	return cerr.NewPublic(
		cerr.CodeIdempotencyConflict,
		"error.idempotency_key_conflicts_with_an_existing_request",
		cause,
		cerr.Details{
			Fields: []string{"command_id"},
			Violations: []cerr.Violation{
				{
					Code:       "IDEMPOTENCY_CONFLICT",
					MessageKey: "error.idempotency_key_conflicts_with_an_existing_request",
					Fields:     []string{"command_id"},
				},
			},
		},
	)
}

// findDecisionReplay returns the Decision already recorded for a command key.
// A recorded Decision with a different fingerprint is an idempotency conflict.
func findDecisionReplay(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	identity commandIdentity,
) (model.Decision, bool, error) {
	const op = "merchanteligibilityuc.findDecisionReplay"

	existing, err := decisionQ.GetByIdempotencyKey(ctx, identity.key)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Decision{}, false, nil
		}

		return model.Decision{}, false, fmt.Errorf("%s: load decision: %w", op, err)
	}

	if existing.IdempotencyFingerprint != identity.fingerprint {
		return model.Decision{}, false, idempotencyConflict(
			fmt.Errorf("%s: command id reused with different inputs", op),
		)
	}

	return existing, true, nil
}

// recordDecision persists an immutable admin Decision for an eligibility.
func recordDecision(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	targetType model.DecisionTargetType,
	targetID uuid.UUID,
	spec actionSpec,
	reasonCodes []string,
	actor model.SubjectID,
	identity commandIdentity,
	now time.Time,
	previous ...*model.DecisionID,
) (model.Decision, error) {
	const op = "merchanteligibilityuc.recordDecision"

	actorID := actor.UUID()
	var prior *model.DecisionID
	if len(previous) > 0 {
		prior = previous[0]
	}

	decision, err := decisionQ.Create(
		ctx,
		model.EligibilityDecisionType,
		targetType,
		targetID,
		spec.outcome,
		reasonCodes,
		decisionPolicyID,
		decisionPolicyVersion,
		model.IRJurisdiction,
		model.AdminDecisionActorType,
		&actorID,
		prior,
		nil,
		nil,
		now,
		now,
		identity.key,
		identity.fingerprint,
	)
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: create decision: %w", op, err)
	}

	return decision, nil
}

// merchantFromAuth derives the merchant identity from trusted auth only.
func merchantFromAuth(op string, auth permission.AuthContext) (model.ExternalMerchantID, error) {
	if auth.SubjectID.IsZero() {
		return model.ExternalMerchantID{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated subject is required", op))
	}

	return auth.SubjectID.AsExternalMerchantID(), nil
}

// adminFromAuth requires an authenticated admin subject.
func adminFromAuth(op string, auth permission.AuthContext) (model.SubjectID, error) {
	if auth.SubjectID.IsZero() {
		return model.SubjectID{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated subject is required", op))
	}

	return auth.SubjectID, nil
}

// requireRequestableProfile loads the merchant's BNPL profile for an
// eligibility request. A merchant without a profile has not been through
// participation yet; a terminated profile can never request eligibility.
func requireRequestableProfile(
	ctx context.Context,
	profileQ repo.MerchantProfileTxQueryer,
	merchantID model.ExternalMerchantID,
) (model.MerchantProfile, error) {
	const op = "merchanteligibilityuc.requireRequestableProfile"

	profile, err := profileQ.GetByMerchantID(ctx, merchantID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantProfile{}, cerr.Conflict(
				fmt.Errorf("%s: merchant has no BNPL profile; participation must be approved first: %w", op, err),
			)
		}

		return model.MerchantProfile{}, fmt.Errorf("%s: load merchant profile: %w", op, err)
	}

	if profile.Status.IsTerminal() {
		return model.MerchantProfile{}, cerr.Conflict(
			fmt.Errorf("%s: merchant profile status %q cannot request eligibility", op, profile.Status),
		)
	}

	return profile, nil
}

// transitionError reports a status move the eligibility forbids.
func transitionError(op string, err error) error {
	return cerr.Conflict(fmt.Errorf("%s: %w", op, err))
}
