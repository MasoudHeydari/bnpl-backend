package agreementuc

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

	// Evidence is a retired compatibility field. It is never consumed or persisted.
	Evidence json.RawMessage

	partyType model.AgreementPartyType
	partyID   uuid.UUID
}

// AcceptForPartner accepts the exact agreement for a partner. The path's
// requested partner is not a trusted identity; local legal authority binds
// a new signature, and an existing receipt binds only that prior signer.
func (uc *UseCase) AcceptForPartner(ctx context.Context, partner model.BusinessPartnerID, in AcceptInput) (Output, error) {
	in.partyType, in.partyID = model.BusinessPartnerAgreementPartyType, partner.UUID()
	return uc.Accept(ctx, in)
}

type acceptIntent struct {
	AgreementID     model.AgreementID
	SubjectID       model.SubjectID
	PartyType       model.AgreementPartyType
	PartyID         uuid.UUID
	TenantID        model.TenantID
	ContextID       model.ContextID
	SHA256          string
	TemplateVersion int
}

// Accept captures one distinct signer's acknowledgment of the exact issued
// document. Command receipt → partner (when applicable) → agreement → exact
// authority rows in ID order. Authority management never locks agreements.
func (uc *UseCase) Accept(ctx context.Context, in AcceptInput) (Output, error) {
	const op = "agreementuc.UseCase.Accept"
	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() || auth.SubjectID != in.Signer {
		return Output{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated signer is required", op))
	}

	if !acceptPermission(auth, in.partyType) || in.partyID == uuid.Nil {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: authorized signer scope is required", op))
	}

	in.DocumentSHA256 = strings.ToLower(strings.TrimSpace(in.DocumentSHA256))
	if _, err := hex.DecodeString(in.DocumentSHA256); err != nil || len(in.DocumentSHA256) != 64 ||
		in.TemplateVersion <= 0 || in.AgreementID.IsZero() || in.CommandID == uuid.Nil {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement, command, digest and template version are required", op))
	}

	intent := acceptIntent{in.AgreementID, auth.SubjectID, in.partyType, in.partyID,
		auth.TenantID, auth.ContextID, in.DocumentSHA256, in.TemplateVersion}
	var agreement model.Agreement
	var priorSigner bool
	// Read immutable ownership before the global receipt. A prior signer is only
	// a preflight hint; the write transaction checks exact evidence again.
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := uc.agreements.Conn(conn)
		var readErr error
		agreement, readErr = q.GetByID(ctx, in.AgreementID)
		if readErr != nil {
			return readErr
		}

		if err := in.matchesParty(agreement); err != nil {
			return err
		}

		if agreement.AgreementType.IsMerchantOnboardingV1() {
			return cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
		}

		if agreement.AgreementType != model.MerchantCooperationAgreementType {
			return nil
		}

		if err := in.matchesDocument(agreement); err != nil {
			return err
		}

		acceptances, err := q.ListAcceptances(ctx, agreement.ID)
		if err != nil {
			return err
		}

		priorSigner = acceptanceOf(acceptances, auth.SubjectID) != nil
		return nil
	})
	if err != nil {
		return Output{}, err
	}

	var reference merchant.MerchantRef
	var preflightErr error
	const operation = "agreement.accept"
	if agreement.AgreementType == model.MerchantCooperationAgreementType && !priorSigner {
		_, found, err := commandreceipt.Read[Output](
			ctx,
			uc.pool,
			uc.commandReceipts,
			in.CommandID,
			operation,
			intent,
		)
		if err != nil {
			return Output{}, err
		}

		if !found && agreement.Status == model.PendingAcceptanceAgreementStatus {
			reference, preflightErr = uc.prepareMerchantAttribution(ctx, agreement)
		}
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			return uc.acceptLocked(
				ctx,
				tx,
				in,
				auth,
				reference,
				preflightErr,
			)
		},
	)
	if err != nil {
		return Output{}, err
	}

	out.Replayed = replayed || out.Replayed
	return out, nil
}

func acceptPermission(auth permission.AuthContext, party model.AgreementPartyType) bool {
	// LOCAL TEST: permission grants are not enforced.
	_ = auth
	switch party {
	case model.MerchantAgreementPartyType:
		return true
		// return auth.HasAnyPermission(permission.AgreementsAcceptMerchant)

	case model.BusinessPartnerAgreementPartyType:
		return true
		// return auth.HasAnyPermission(permission.AgreementsAcceptBusinessPartner)

	default:
		return false
	}
}

func (in AcceptInput) matchesParty(agreement model.Agreement) error {
	id, err := partyID(agreement)
	if err != nil {
		return err
	}

	if agreement.PartyType != in.partyType || id != in.partyID || agreement.Status == model.DraftAgreementStatus {
		return cerr.ResourceNotFound(fmt.Errorf("agreement not found"))
	}

	return nil
}

func (uc *UseCase) acceptLocked(
	ctx context.Context,
	tx repo.Tx,
	in AcceptInput,
	auth permission.AuthContext,
	reference merchant.MerchantRef,
	preflightErr error,
) (Output, error) {
	const op = "agreementuc.UseCase.acceptLocked"
	q := uc.agreements.Tx(tx)
	agreement, err := uc.lockAgreementForWrite(ctx, tx, in.AgreementID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: lock agreement: %w", op, err)
	}

	if err := in.matchesParty(agreement); err != nil {
		return Output{}, err
	}

	if err := in.matchesDocument(agreement); err != nil {
		return Output{}, err
	}

	acceptances, err := q.ListAcceptances(ctx, agreement.ID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: list acceptances: %w", op, err)
	}

	if prior := acceptanceOf(acceptances, auth.SubjectID); prior != nil {
		if prior.DocumentSHA256 != in.DocumentSHA256 || prior.TemplateVersion != in.TemplateVersion {
			return Output{}, cerr.Conflict(fmt.Errorf("%s: prior signature references a different document", op))
		}

		return Output{Agreement: agreement, Acceptance: prior, Replayed: true}, nil
	}

	if agreement.Status != model.PendingAcceptanceAgreementStatus {
		return Output{}, cerr.Conflict(fmt.Errorf("%s: agreement is not pending acceptance", op))
	}

	if agreement.AgreementType == model.MerchantCooperationAgreementType {
		if preflightErr != nil {
			return Output{}, preflightErr
		}

		if err := uc.requireMerchantAttribution(ctx, tx, agreement, reference); err != nil {
			return Output{}, err
		}
	}

	authority, now, err := uc.lockSigningAuthority(ctx, tx, agreement, in)
	if err != nil {
		return Output{}, err
	}

	if agreement.ValidTo != nil && !now.Before(*agreement.ValidTo) {
		return Output{}, cerr.Conflict(fmt.Errorf("%s: agreement validity window has ended", op))
	}

	evidence, err := json.Marshal(acceptanceEvidence{
		Version:                     1,
		Actor:                       auth.SubjectID,
		Subject:                     auth.SubjectID,
		AuthenticatedTenant:         optionalTenant(auth.TenantID),
		AuthenticatedContext:        optionalContext(auth.ContextID),
		AuthSource:                  acceptanceAuthSourceTrustedGateway,
		PartyType:                   agreement.PartyType,
		PartyID:                     in.partyID,
		AgreementID:                 agreement.ID,
		TemplateVersion:             agreement.TemplateVersion,
		DocumentSHA256:              agreement.DocumentSHA256,
		AuthorityID:                 authority.ID,
		AuthorityEvidenceSHA256:     authority.EvidenceSHA256,
		AuthorityApprovalDecisionID: authority.LastDecisionID,
		AcceptedAt:                  now,
		CorrelationID:               uuid.New(),
	})
	if err != nil {
		return Output{}, fmt.Errorf("%s: encode trusted evidence: %w", op, err)
	}

	accepted, err := q.CreateAcceptance(ctx, model.AgreementAcceptance{
		AgreementID:        agreement.ID,
		SignerSubjectID:    auth.SubjectID,
		SigningAuthorityID: authority.ID,
		DocumentSHA256:     agreement.DocumentSHA256,
		TemplateVersion:    agreement.TemplateVersion,
		AcceptedAt:         now,
		Evidence:           evidence,
	})
	if err != nil {
		return Output{}, fmt.Errorf("%s: create acceptance: %w", op, err)
	}

	out := Output{Agreement: agreement, Acceptance: &accepted}
	if !agreement.HasRequiredAcceptances(append(acceptances, accepted)) ||
		(agreement.ValidFrom != nil && now.Before(*agreement.ValidFrom)) {
		return out, nil
	}

	actor := auth.SubjectID.UUID()
	decisionsQ := uc.decisions.Tx(tx)
	decision, err := decisionsQ.Create(
		ctx,
		model.EligibilityDecisionType,
		model.AgreementDecisionTargetType,
		agreement.ID.UUID(),
		model.ApprovedDecisionOutcome,
		[]string{model.AgreementActivatedDecisionReason},
		decisionPolicyID,
		decisionPolicyVersion,
		model.IRJurisdiction,
		model.SystemDecisionActorType,
		&actor,
		agreement.LastDecisionID,
		nil,
		nil,
		now,
		now,
		"",
		"",
	)
	if err != nil {
		return Output{}, fmt.Errorf("%s: record activation decision: %w", op, err)
	}

	activated, err := uc.activateAcceptedAgreement(
		ctx,
		tx,
		agreement,
		decision.ID,
		now,
	)
	if err != nil {
		return Output{}, fmt.Errorf("%s: activate agreement: %w", op, err)
	}

	return Output{Agreement: activated, Acceptance: &accepted, Decision: &decision}, nil
}

func (uc *UseCase) lockSigningAuthority(ctx context.Context, tx repo.Tx, agreement model.Agreement, in AcceptInput) (model.SigningAuthority, time.Time, error) {
	q := uc.signingAuthorities.Tx(tx)
	candidates, err := q.ListBySubject(ctx, in.Signer, model.ApprovedSigningAuthorityStatus)
	if err != nil {
		return model.SigningAuthority{}, time.Time{}, err
	}

	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID.String() < candidates[j].ID.String() })
	for _, candidate := range candidates {
		if !candidate.CoversParty(in.partyType, in.partyID) {
			continue
		}

		// Take an actual lock even if time could have expired since listing.
		current, err := q.LockByID(ctx, candidate.ID)
		if err != nil {
			return model.SigningAuthority{}, time.Time{}, err
		}

		now := uc.clock.Now().UTC().Truncate(time.Microsecond)
		if current.CanSign(in.Signer, agreement, now) {
			return current, now, nil
		}
	}

	return model.SigningAuthority{}, time.Time{}, cerr.Forbidden(fmt.Errorf("signer has no current authority for this agreement"))
}

const acceptanceAuthSourceTrustedGateway = "trusted_gateway"

// No client evidence, token, IP, headers or user agent is trusted or retained.
// CorrelationID is generated by the server for this recorded acknowledgment,
// not copied from the spoofable trace/correlation headers.
type acceptanceEvidence struct {
	Version                     int                      `json:"version"`
	Actor                       model.SubjectID          `json:"actor_id"`
	Subject                     model.SubjectID          `json:"authenticated_subject_id"`
	AuthenticatedTenant         *model.TenantID          `json:"authenticated_tenant_id,omitempty"`
	AuthenticatedContext        *model.ContextID         `json:"authenticated_context_id,omitempty"`
	AuthSource                  string                   `json:"authentication_source"`
	PartyType                   model.AgreementPartyType `json:"party_type"`
	PartyID                     uuid.UUID                `json:"party_id"`
	AgreementID                 model.AgreementID        `json:"agreement_id"`
	TemplateVersion             int                      `json:"template_version"`
	DocumentSHA256              string                   `json:"document_sha256"`
	AuthorityID                 model.SigningAuthorityID `json:"signing_authority_id"`
	AuthorityEvidenceSHA256     string                   `json:"signing_authority_evidence_sha256"`
	AuthorityApprovalDecisionID *model.DecisionID        `json:"signing_authority_approval_decision_id,omitempty"`
	AcceptedAt                  time.Time                `json:"accepted_at"`
	CorrelationID               uuid.UUID                `json:"correlation_id"`
}

func optionalTenant(value model.TenantID) *model.TenantID {
	if value.IsZero() {
		return nil
	}

	return &value
}

func optionalContext(value model.ContextID) *model.ContextID {
	if value.IsZero() {
		return nil
	}

	return &value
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

func (in AcceptInput) matchesDocument(agreement model.Agreement) error {
	if in.DocumentSHA256 != agreement.DocumentSHA256 || in.TemplateVersion != agreement.TemplateVersion {
		return cerr.Conflict(fmt.Errorf("acceptance must reference the exact issued document"))
	}

	return nil
}
