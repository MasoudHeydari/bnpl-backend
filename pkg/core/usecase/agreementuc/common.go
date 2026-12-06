package agreementuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	// decisionPolicyID identifies agreement lifecycle Decisions.
	decisionPolicyID = "agreement"

	// decisionPolicyVersion is the agreement lifecycle rule version.
	decisionPolicyVersion = "v1"

	// fingerprintVersion namespaces the idempotency fingerprint material.
	fingerprintVersion = "agreement:v1:"

	// pdfContentType is the media type of every stored agreement document.
	pdfContentType = "application/pdf"
)

// inTx leases a connection and converts it to a transaction immediately.
func (uc *UseCase) inTx(ctx context.Context, handler repo.TxHandler) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, handler)
	})
}

// mapDomainError classifies model-level failures into public error codes.
// Already classified errors are returned unchanged.
func mapDomainError(err error) error {
	if err == nil {
		return nil
	}

	if _, ok := errors.AsType[*cerr.Error](err); ok {
		return err
	}

	switch {
	case errors.Is(err, model.ErrInvalidAgreement),
		errors.Is(err, model.ErrInvalidAgreementType),
		errors.Is(err, model.ErrInvalidAgreementStatus),
		errors.Is(err, model.ErrInvalidAgreementPartyType),
		errors.Is(err, model.ErrInvalidAgreementTemplate),
		errors.Is(err, model.ErrInvalidAgreementTemplateStatus),
		errors.Is(err, model.ErrInvalidAgreementAcceptance),
		errors.Is(err, model.ErrInvalidDecisionReasonCode):
		return cerr.InvalidArgument(err)

	case errors.Is(err, model.ErrAgreementTemplateVersionImmutable):
		return cerr.Conflict(err)

	default:
		return err
	}
}

// command identifies one idempotent management command.
type command struct {
	// action is the stable command name (for example "generate").
	action string

	// targetID is the entity (or owning party) the command applies to.
	targetID uuid.UUID

	// commandID is the caller-supplied idempotency token.
	commandID uuid.UUID

	// parts are the material inputs hashed into the fingerprint.
	parts []string
}

// identity returns the Decision idempotency key and fingerprint.
func (uc *UseCase) identity(c command) (string, string, error) {
	const op = "agreementuc.UseCase.identity"

	if c.commandID == uuid.Nil {
		return "", "", cerr.InvalidArgument(fmt.Errorf("%s: command id is required", op))
	}

	key := "agreement:" + c.action + ":" + c.targetID.String() + ":" + c.commandID.String()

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
	decisionQ repo.DecisionQueryer,
	key string,
	fingerprint string,
) (model.Decision, bool, error) {
	const op = "agreementuc.findReplay"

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
	targetID     model.AgreementID
	outcome      model.DecisionOutcome
	reasonCodes  []string
	actorID      uuid.UUID
	prior        *model.DecisionID
	key          string
	fingerprint  string
	now          time.Time
}

// recordDecision persists an immutable admin Decision about an agreement.
func recordDecision(
	ctx context.Context,
	decisionQ repo.DecisionTxQueryer,
	spec decisionSpec,
) (model.Decision, error) {
	const op = "agreementuc.recordDecision"

	if spec.actorID == uuid.Nil {
		return model.Decision{}, cerr.InvalidArgument(fmt.Errorf("%s: actor id is required", op))
	}

	actorID := spec.actorID

	decision, err := decisionQ.Create(
		ctx,
		spec.decisionType,
		model.AgreementDecisionTargetType,
		spec.targetID.UUID(),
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

// partyID returns the polymorphic party identifier of an agreement.
func partyID(agreement model.Agreement) (uuid.UUID, error) {
	const op = "agreementuc.partyID"

	switch agreement.PartyType {
	case model.MerchantAgreementPartyType:
		if agreement.MerchantProfileID != nil {
			return agreement.MerchantProfileID.UUID(), nil
		}

	case model.BusinessPartnerAgreementPartyType:
		if agreement.BusinessPartnerID != nil {
			return agreement.BusinessPartnerID.UUID(), nil
		}
	}

	return uuid.Nil, cerr.InternalError(fmt.Errorf("%s: agreement %s has no party", op, agreement.ID))
}

// Output is the result of an agreement command.
type Output struct {
	// Agreement is the agreement after the command.
	Agreement model.Agreement

	// Acceptance is the signer acceptance recorded or replayed by Accept.
	Acceptance *model.AgreementAcceptance

	// Decision is the Decision recorded (or replayed) by the command; nil when
	// the command recorded none, for example an acceptance that did not yet
	// complete the required signatures.
	Decision *model.Decision

	// Replayed reports that the command had already been applied and the
	// original outcome was returned.
	Replayed bool
}
