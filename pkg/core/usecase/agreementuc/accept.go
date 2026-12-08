package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// maxEvidenceBytes bounds the non-sensitive acceptance evidence.
const maxEvidenceBytes = 8 << 10

// AcceptInput describes one signer's acceptance of an agreement document.
type AcceptInput struct {
	// CommandID is the caller-supplied idempotency token.
	CommandID uuid.UUID

	// AgreementID identifies the agreement.
	AgreementID model.AgreementID

	// Signer is the authenticated Identity Service subject who signs.
	Signer model.SubjectID

	// DocumentSHA256 is the digest of the document the signer saw; it must
	// equal the stored document digest.
	DocumentSHA256 string

	// TemplateVersion is the template version of the document the signer saw.
	TemplateVersion int

	// Evidence is non-sensitive client evidence (user agent, locale, ...).
	Evidence json.RawMessage
}

// Accept records one signer's acceptance and activates the agreement once the
// required number of distinct signers accepted the exact document.
//
// It fails closed: the agreement must be pending acceptance and inside its
// validity window; the hash and template version must match the stored
// document; and the signer must hold an approved, currently valid
// SigningAuthority for the agreement's party. A signer who already accepted
// gets the original acceptance back (replay) instead of a second row.
func (uc *UseCase) Accept(ctx context.Context, input AcceptInput) (Output, error) {
	const op = "agreementuc.UseCase.Accept"

	input.DocumentSHA256 = strings.ToLower(strings.TrimSpace(input.DocumentSHA256))

	if input.AgreementID.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", op))
	}

	if input.Signer.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: signer is required", op))
	}

	if input.DocumentSHA256 == "" || input.TemplateVersion <= 0 {
		return Output{}, cerr.InvalidArgument(
			fmt.Errorf("%s: document sha256 and a positive template version are required", op),
		)
	}

	if len(input.Evidence) > maxEvidenceBytes {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: evidence exceeds %d bytes", op, maxEvidenceBytes))
	}

	evidence := snapshotOrEmpty(input.Evidence)
	if !json.Valid(evidence) {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: evidence is not valid JSON", op))
	}

	key, fingerprint, err := uc.identity(command{
		action:    "accept",
		targetID:  input.AgreementID.UUID(),
		commandID: input.CommandID,
		parts: []string{
			input.Signer.String(),
			input.DocumentSHA256,
			strconv.Itoa(input.TemplateVersion),
		},
	})
	if err != nil {
		return Output{}, err
	}

	var output Output

	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		agreementQ := uc.agreements.Tx(tx)
		decisionQ := uc.decisions.Tx(tx)
		authorityQ := uc.signingAuthorities.Tx(tx)

		agreement, err := uc.lockAgreementForWrite(ctx, tx, input.AgreementID)
		if err != nil {
			return fmt.Errorf("%s: lock agreement: %w", op, err)
		}

		acceptances, err := agreementQ.ListAcceptances(ctx, agreement.ID)
		if err != nil {
			return fmt.Errorf("%s: list acceptances: %w", op, err)
		}

		existingAcceptance := acceptanceOf(acceptances, input.Signer)

		prior, found, err := findReplay(ctx, decisionQ, key, fingerprint)
		if err != nil {
			return err
		}

		if found {
			output = Output{Agreement: agreement, Acceptance: existingAcceptance, Decision: &prior, Replayed: true}

			return nil
		}

		if existingAcceptance != nil {
			if existingAcceptance.DocumentSHA256 != input.DocumentSHA256 ||
				existingAcceptance.TemplateVersion != input.TemplateVersion {
				return cerr.Conflict(fmt.Errorf("%s: signer already accepted a different document", op))
			}

			output = Output{Agreement: agreement, Acceptance: existingAcceptance, Replayed: true}

			return nil
		}

		if agreement.Status != model.PendingAcceptanceAgreementStatus {
			return cerr.Conflict(
				fmt.Errorf("%s: agreement is %s, not pending acceptance", op, agreement.Status),
			)
		}

		now := uc.clock.Now().UTC()

		if agreement.ValidTo != nil && !now.Before(*agreement.ValidTo) {
			return cerr.Conflict(fmt.Errorf("%s: agreement validity window has ended", op))
		}

		if agreement.DocumentSHA256 == "" || input.DocumentSHA256 != agreement.DocumentSHA256 {
			return cerr.Conflict(fmt.Errorf("%s: document sha256 does not match the agreement document", op))
		}

		if input.TemplateVersion != agreement.TemplateVersion {
			return cerr.Conflict(fmt.Errorf("%s: template version does not match the agreement", op))
		}

		party, err := partyID(agreement)
		if err != nil {
			return err
		}

		authority, err := authorityQ.FindApprovedForSigner(ctx, input.Signer, agreement.PartyType, party, now)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return cerr.Forbidden(
					fmt.Errorf("%s: signer has no approved signing authority for the party", op),
				)
			}

			return fmt.Errorf("%s: find signing authority: %w", op, err)
		}

		if !authority.CanSign(input.Signer, agreement.PartyType, party, now) {
			return cerr.Forbidden(fmt.Errorf("%s: signing authority is not valid for the signer and party", op))
		}

		accepted, err := agreementQ.CreateAcceptance(ctx, model.AgreementAcceptance{
			AgreementID:        agreement.ID,
			SignerSubjectID:    input.Signer,
			SigningAuthorityID: authority.ID,
			DocumentSHA256:     agreement.DocumentSHA256,
			TemplateVersion:    agreement.TemplateVersion,
			AcceptedAt:         now,
			Evidence:           evidence,
		})
		if err != nil {
			return fmt.Errorf("%s: create acceptance: %w", op, err)
		}

		output = Output{Agreement: agreement, Acceptance: &accepted}

		if !agreement.HasRequiredAcceptances(append(acceptances, accepted)) {
			return nil
		}

		decision, err := recordDecision(ctx, decisionQ, decisionSpec{
			decisionType: model.EligibilityDecisionType,
			targetID:     agreement.ID,
			outcome:      model.ApprovedDecisionOutcome,
			reasonCodes:  []string{model.AgreementActivatedDecisionReason},
			actorID:      input.Signer.UUID(),
			prior:        agreement.LastDecisionID,
			key:          key,
			fingerprint:  fingerprint,
			now:          now,
		})
		if err != nil {
			return err
		}

		activated, err := agreementQ.UpdateStatus(ctx, agreement.ID, model.ActiveAgreementStatus, &decision.ID, now)
		if err != nil {
			return fmt.Errorf("%s: activate agreement: %w", op, err)
		}

		output = Output{Agreement: activated, Acceptance: &accepted, Decision: &decision}

		return nil
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}

// acceptanceOf returns the signer's acceptance, or nil when there is none.
func acceptanceOf(acceptances []model.AgreementAcceptance, signer model.SubjectID) *model.AgreementAcceptance {
	for i := range acceptances {
		if acceptances[i].SignerSubjectID == signer {
			found := acceptances[i]

			return &found
		}
	}

	return nil
}
