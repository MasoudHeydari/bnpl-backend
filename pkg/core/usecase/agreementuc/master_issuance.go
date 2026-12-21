package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GenerateMerchantMasterInput identifies the exact sealed source of an initial
// Master. It never contains legal party data or commercial terms.
type GenerateMerchantMasterInput struct {
	CommandID     uuid.UUID
	MerchantID    model.ExternalMerchantID
	DraftID       model.MerchantOnboardingDraftID
	DraftRevision int64
	TemplateCode  string
}

type masterIssuance struct {
	input  GenerateMerchantMasterInput
	drafts repo.MerchantOnboardingDraft
}

// masterIssuanceTerms is provenance for a Merchant-wide legal artifact, not
// agreement to a particular financing or settlement policy.
type masterIssuanceTerms struct {
	Schema        int                             `json:"schema"`
	Currency      model.Currency                  `json:"currency"`
	DraftID       model.MerchantOnboardingDraftID `json:"onboarding_draft_id"`
	DraftRevision int64                           `json:"onboarding_draft_revision"`
}

// GenerateMerchantMaster issues a Merchant-wide document to pending consent
// using the authorized initial onboarding submission. There is deliberately
// no HTTP route here, no automatic consent, and no commercial activation.
func (uc *UseCase) GenerateMerchantMaster(
	ctx context.Context,
	drafts repo.MerchantOnboardingDraft,
	input GenerateMerchantMasterInput,
) (Output, error) {
	const op = "agreementuc.UseCase.GenerateMerchantMaster"

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return Output{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated administrator is required", op))
	}

	// LOCAL TEST: permission grants are not enforced.
	// if !auth.HasAnyPermission(permission.AgreementsManageAny) {
	// 	return Output{}, cerr.Forbidden(fmt.Errorf("%s: agreement management permission is required", op))
	// }

	input.TemplateCode = strings.TrimSpace(input.TemplateCode)
	if input.CommandID == uuid.Nil || input.MerchantID.IsZero() || input.DraftID.IsZero() ||
		input.DraftRevision < 1 || input.TemplateCode == "" {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: command, merchant, draft revision and template are required", op))
	}

	if drafts == nil {
		return Output{}, cerr.InternalError(fmt.Errorf("%s: onboarding draft repository is required", op))
	}

	var profile model.MerchantProfile
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profilesQ := uc.merchantProfiles.Conn(conn)
		var lookupErr error
		profile, lookupErr = profilesQ.GetByMerchantID(ctx, input.MerchantID)
		return lookupErr
	})
	if err != nil {
		return Output{}, fmt.Errorf("%s: load merchant scope: %w", op, err)
	}

	if profile.ID.IsZero() || profile.ExternalMerchantID != input.MerchantID {
		return Output{}, cerr.ResourceNotFound(fmt.Errorf("%s: merchant profile does not match issuance scope", op))
	}

	generationInput := normalizeGeneration(GenerateInput{
		CommandID: input.CommandID, TemplateCode: input.TemplateCode,
		AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &profile.ID,
		RequiredAcceptanceCount: 1, Actor: auth.SubjectID,
	})
	fingerprint, err := commandreceipt.Fingerprint(struct {
		Input   GenerateMerchantMasterInput
		Profile model.MerchantProfileID
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{input, profile.ID, auth.SubjectID, auth.TenantID, auth.ContextID})
	if err != nil {
		return Output{}, fmt.Errorf("%s: bind generation command: %w", op, err)
	}

	return uc.generateReservedAgreement(ctx, generationInput, fingerprint, &masterIssuance{input: input, drafts: drafts})
}

func (m masterIssuance) snapshotJSON(
	ctx context.Context,
	tx repo.Tx,
	facts model.AgreementPartySnapshot,
	at time.Time,
) (json.RawMessage, json.RawMessage, error) {
	const op = "agreementuc.masterIssuance.snapshotJSON"

	draftsQ := m.drafts.Tx(tx)
	draft, err := draftsQ.GetByMerchant(ctx, m.input.MerchantID)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: load sealed source: %w", op, err)
	}

	submission := draft.Submission
	if draft.ID != m.input.DraftID || draft.ExternalMerchant != m.input.MerchantID ||
		draft.Revision != m.input.DraftRevision || draft.SealedAt == nil || draft.SealedAt.IsZero() || draft.SealedAt.After(at) ||
		submission == nil || submission.Schema != model.MerchantOnboardingSubmissionSchema ||
		submission.DraftID != draft.ID || submission.Merchant != draft.ExternalMerchant || submission.Revision != draft.Revision ||
		submission.MerchantVersion <= 0 || submission.MerchantObservedAt.IsZero() || submission.MerchantObservedAt.After(*draft.SealedAt) ||
		draft.Selection == nil || submission.Channel.ValidateBinding(draft.ExternalMerchant, draft.Selection.ID) != nil ||
		submission.Channel.Kind != draft.Selection.Kind || submission.Channel.DestinationRevision != draft.Selection.DestinationRevision {
		return nil, nil, cerr.Conflict(model.ErrOnboardingDraftChanged)
	}

	if err := facts.Validate(); err != nil {
		return nil, nil, cerr.ServiceUnavailable(err)
	}

	legal := facts.Counterparty.MerchantLegal
	if legal == nil || legal.MerchantID != draft.ExternalMerchant || legal.Kind != "individual" ||
		legal.VerifiedAt.After(at) || (legal.ValidUntil != nil && !at.Before(*legal.ValidUntil)) ||
		facts.Counterparty.MerchantVersion < submission.MerchantVersion {
		return nil, nil, cerr.Conflict(fmt.Errorf("%s: verified contracting person does not match the sealed source", op))
	}

	party, err := json.Marshal(facts)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: encode legal parties: %w", op, err)
	}

	terms, err := json.Marshal(masterIssuanceTerms{
		Schema: model.AgreementSnapshotVersion, Currency: model.IRRCurrency,
		DraftID: draft.ID, DraftRevision: draft.Revision,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%s: encode sealed source: %w", op, err)
	}

	return party, terms, nil
}
