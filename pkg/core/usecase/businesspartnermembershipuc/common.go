package businesspartnermembershipuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	// decisionPolicyID identifies membership lifecycle Decisions.
	decisionPolicyID = "business-partner-membership"

	// decisionPolicyVersion is the membership lifecycle rule version.
	decisionPolicyVersion = "v1"

	// fingerprintVersion namespaces the idempotency fingerprint material.
	fingerprintVersion = "business-partner-membership:v1:"
)

// command identifies one idempotent management command.
type command struct {
	// action is the stable command name (for example "activate").
	action string

	// targetID is the entity the command applies to.
	targetID uuid.UUID

	// commandID is the caller-supplied idempotency token.
	commandID uuid.UUID

	// parts are the material inputs hashed into the fingerprint.
	parts []string
}

// identity returns the Decision idempotency key and fingerprint.
func (uc *UseCase) identity(c command) (string, string, error) {
	const op = "businesspartnermembershipuc.UseCase.identity"

	if c.commandID == uuid.Nil {
		return "", "", cerr.InvalidArgument(fmt.Errorf("%s: command id is required", op))
	}

	key := "membership:" + c.action + ":" + c.targetID.String() + ":" + c.commandID.String()

	raw := fingerprintVersion + c.action + "|" + c.targetID.String() + "|" + strings.Join(c.parts, "|")

	value, err := uc.fingerprintHasher.Hash(raw)
	if err != nil {
		return "", "", fmt.Errorf("%s: hash fingerprint: %w", op, err)
	}

	err = value.Validate()
	if err != nil {
		return "", "", fmt.Errorf("%s: validate fingerprint: %w", op, err)
	}

	return key, value.String(), nil
}

// findReplay returns the Decision already recorded for a command key. A
// recorded Decision with a different fingerprint is an idempotency conflict.
func findReplay(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	key string,
	fingerprint string,
) (model.Decision, bool, error) {
	const op = "businesspartnermembershipuc.findReplay"

	existing, err := decisionQ.GetByIdempotencyKey(ctx, key)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Decision{}, false, nil
		}

		return model.Decision{}, false, fmt.Errorf("%s: load decision: %w", op, err)
	}

	if existing.IdempotencyFingerprint != fingerprint {
		return model.Decision{}, false, idempotencyConflict(
			fmt.Errorf("%s: command id reused with different inputs", op),
		)
	}

	return existing, true, nil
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

// decisionSpec describes a Decision to record.
type decisionSpec struct {
	decisionType model.DecisionType
	targetType   model.DecisionTargetType
	targetID     uuid.UUID
	outcome      model.DecisionOutcome
	reasonCodes  []string
	actorID      uuid.UUID
	prior        *model.DecisionID
	key          string
	fingerprint  string
	now          time.Time
}

// recordDecision persists an immutable admin Decision.
func recordDecision(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	spec decisionSpec,
) (model.Decision, error) {
	const op = "businesspartnermembershipuc.recordDecision"

	if spec.actorID == uuid.Nil {
		return model.Decision{}, cerr.InvalidArgument(fmt.Errorf("%s: actor id is required", op))
	}

	actorID := spec.actorID

	decision, err := decisionQ.Create(
		ctx,
		spec.decisionType,
		spec.targetType,
		spec.targetID,
		spec.outcome,
		spec.reasonCodes,
		decisionPolicyID,
		decisionPolicyVersion,
		model.IRJurisdiction,
		model.AdminDecisionActorType,
		&actorID,
		spec.prior,
		nil,
		nil,
		spec.now,
		spec.now,
		spec.key,
		spec.fingerprint,
	)
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: create decision: %w", op, err)
	}

	return decision, nil
}

// validateMembershipInput rejects commands that do not identify a membership.
func validateMembershipInput(op string, input MembershipInput) error {
	if input.BusinessPartnerID.IsZero() || input.MembershipID.IsZero() {
		return cerr.InvalidArgument(
			fmt.Errorf("%s: business partner id and membership id are required", op),
		)
	}

	return nil
}

// lockedMembership is a membership together with the locked credit scope
// state of its owner.
type lockedMembership struct {
	membership model.BusinessPartnerMembership
	state      model.CreditOwnerCreditState
}

// lockMembership locks the credit owner scope fence and then the membership.
// Locking the owner first serializes every command and purchase of one legal
// person. The membership must belong to the business partner.
func (uc *UseCase) lockMembership(
	ctx context.Context,
	tx repo.Tx,
	businessPartnerID model.BusinessPartnerID,
	membershipID model.BusinessPartnerMembershipID,
) (lockedMembership, error) {
	const op = "businesspartnermembershipuc.UseCase.lockMembership"

	if businessPartnerID.IsZero() || membershipID.IsZero() {
		return lockedMembership{}, cerr.InvalidArgument(
			fmt.Errorf("%s: business partner id and membership id are required", op),
		)
	}

	membershipQ := uc.memberships.Tx(tx)
	ownerQ := uc.creditOwners.Tx(tx)

	probe, err := membershipQ.GetByID(ctx, membershipID)
	if err != nil {
		return lockedMembership{}, fmt.Errorf("%s: load membership: %w", op, err)
	}

	if probe.BusinessPartnerID != businessPartnerID {
		return lockedMembership{}, cerr.ResourceNotFound(
			fmt.Errorf("%s: membership does not belong to the business partner", op),
		)
	}

	state, err := ownerQ.LockCreditState(ctx, probe.CreditOwnerID)
	if err != nil {
		return lockedMembership{}, fmt.Errorf("%s: lock credit owner: %w", op, err)
	}

	membership, err := membershipQ.LockByID(ctx, membershipID)
	if err != nil {
		return lockedMembership{}, fmt.Errorf("%s: lock membership: %w", op, err)
	}

	if membership.IsOpen() && (state.OpenMembershipID == nil || *state.OpenMembershipID != membership.ID) {
		return lockedMembership{}, cerr.InternalError(
			fmt.Errorf("%s: credit owner scope fence disagrees with the open membership", op),
		)
	}

	return lockedMembership{membership: membership, state: state}, nil
}

// transitionError reports a lifecycle move the membership status forbids.
func transitionError(
	op string,
	from model.BusinessPartnerMembershipStatus,
	to model.BusinessPartnerMembershipStatus,
) error {
	return cerr.Conflict(
		fmt.Errorf("%s: membership cannot move from %s to %s", op, from, to),
	)
}

// openObligationsError reports a command blocked by open obligations.
func openObligationsError(op string, obligations model.CreditOwnerObligations) error {
	return cerr.Conflict(
		fmt.Errorf(
			"%s: credit owner has open obligations (contracts=%d installments=%d payment_attempts=%d checkout_claims=%d)",
			op,
			obligations.OpenContracts,
			obligations.UnpaidInstallments,
			obligations.OpenPaymentAttempts,
			obligations.UnreleasedCheckoutClaims,
		),
	)
}

// restoreScope persists the credit scope after a membership change.
func restoreScope(
	ctx context.Context,
	ownerQ repo.CreditOwnerTxQueryer,
	creditOwnerID model.CreditOwnerID,
	scope *model.CreditScope,
	openMembershipID *model.BusinessPartnerMembershipID,
) error {
	const op = "businesspartnermembershipuc.restoreScope"

	err := ownerQ.SetCreditScope(ctx, creditOwnerID, scope, openMembershipID)
	if err != nil {
		return fmt.Errorf("%s: set credit scope: %w", op, err)
	}

	return nil
}

// organizationalScope returns a pointer to the organizational scope.
func organizationalScope() *model.CreditScope {
	scope := model.OrganizationalCreditScope

	return &scope
}

// personalScope returns a pointer to the personal scope.
func personalScope() *model.CreditScope {
	scope := model.PersonalCreditScope

	return &scope
}
