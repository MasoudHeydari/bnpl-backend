package agreementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const generationOperation = "agreement.generate.v1"

// GenerateInput contains a proposed agreement, never trusted party evidence.
type GenerateInput struct {
	CommandID               uuid.UUID
	TemplateCode            string
	AgreementType           model.AgreementType
	MerchantProfileID       *model.MerchantProfileID
	BusinessPartnerID       *model.BusinessPartnerID
	ChangeKind              model.AgreementChangeKind
	PredecessorID           *model.AgreementID
	MerchantTerms           MerchantTermsProposal
	GuaranteedLimitMinor    uint64
	GuaranteedLimitCurrency model.Currency
	ValidFrom               *time.Time
	ValidTo                 *time.Time
	RequiredAcceptanceCount int
	Actor                   model.SubjectID
}

// MerchantTermsProposal selects existing plans and channels. Optional rate
// bounds are proposed commercial terms; both bounds must be specified. Absent
// bounds freeze the exact effective commission at issuance.
type MerchantTermsProposal struct {
	PlanIDs          []model.FinancingPlanID `json:"plan_ids"`
	Channels         []model.PurchaseChannel `json:"purchase_channels"`
	CommissionMinBPS *model.RateBPS          `json:"commission_min_bps,omitempty"`
	CommissionMaxBPS *model.RateBPS          `json:"commission_max_bps,omitempty"`
}

type generation struct {
	draft    model.Agreement
	template model.AgreementTemplate
	version  model.AgreementTemplateVersion
	replay   *Output
}

type generationReceipt struct {
	Result     Output `json:"result"`
	StorageKey string `json:"storage_key"`
}

// GenerateAgreement reserves trusted inputs and the published template in one
// short transaction, renders outside the transaction, and finalizes the exact
// reservation with an immutable command receipt. A pending reservation is not
// a successful result. Repeating a pending command reuses its snapshot and
// canonical artifact, even after the active template or policy has changed.
func (uc *UseCase) GenerateAgreement(ctx context.Context, input GenerateInput) (Output, error) {
	const op = "agreementuc.UseCase.GenerateAgreement"
	input = normalizeGeneration(input)
	if err := validateGenerateInput(op, input); err != nil {
		return Output{}, err
	}

	fingerprint, err := commandreceipt.Fingerprint(input)
	if err != nil {
		return Output{}, err
	}

	return uc.generateReservedAgreement(ctx, input, fingerprint, nil)
}

func (uc *UseCase) generateReservedAgreement(
	ctx context.Context,
	input GenerateInput,
	fingerprint string,
	master *masterIssuance,
) (Output, error) {
	reservation, err := uc.reserveGeneration(ctx, input, fingerprint, nil, master)
	if err != nil {
		return Output{}, err
	}

	if reservation.replay != nil {
		return *reservation.replay, nil
	}

	if reservation.draft.ID.IsZero() {
		// Remote source I/O is intentionally outside the transaction.
		snapshot, err := uc.generationSource.ResolveParties(ctx, input)
		if err != nil {
			return Output{}, err
		}

		reservation, err = uc.reserveGeneration(ctx, input, fingerprint, &snapshot, master)
		if err != nil {
			return Output{}, err
		}

		if reservation.replay != nil {
			return *reservation.replay, nil
		}
	}

	var frozen model.AgreementPartySnapshot
	if input.AgreementType.PartyType() == model.MerchantAgreementPartyType {
		err := json.Unmarshal(reservation.draft.PartySnapshot, &frozen)
		if err != nil {
			return Output{}, cerr.Conflict(errors.New("invalid reserved merchant legal snapshot"))
		}

		if _, err := uc.generationSource.RevalidateMerchantLegalEvidence(ctx, input, frozen); err != nil {
			return Output{}, err
		}
	}

	document, err := uc.renderAndStore(ctx, reservation)
	if err != nil {
		return Output{}, err
	}

	// Render and storage can outlast the legal evidence. Recheck outside the
	// transaction; no final issuance or receipt is written on a mismatch.
	var merchantVersion int64
	if input.AgreementType.PartyType() == model.MerchantAgreementPartyType {
		merchantVersion, err = uc.generationSource.RevalidateMerchantLegalEvidence(ctx, input, frozen)
		if err != nil {
			return Output{}, err
		}
	}

	var fence repo.OnboardingApplicationFence
	if master != nil {
		fence = master.fence
	}
	return uc.finalizeGeneration(
		ctx,
		input.CommandID,
		fingerprint,
		reservation,
		document,
		frozen,
		merchantVersion,
		fence,
	)
}

func normalizeGeneration(in GenerateInput) GenerateInput {
	in.TemplateCode = strings.TrimSpace(in.TemplateCode)
	if in.GuaranteedLimitCurrency == "" {
		in.GuaranteedLimitCurrency = model.IRRCurrency
	}

	if in.ChangeKind == "" {
		in.ChangeKind = model.InitialAgreementChange
	}

	// Canonical comparisons never depend on a caller's slice order or location.
	in.MerchantTerms.PlanIDs = slices.Clone(in.MerchantTerms.PlanIDs)
	in.MerchantTerms.Channels = slices.Clone(in.MerchantTerms.Channels)
	slices.SortFunc(in.MerchantTerms.PlanIDs, func(a, b model.FinancingPlanID) int {
		return strings.Compare(a.String(), b.String())
	})
	slices.Sort(in.MerchantTerms.Channels)
	if in.ValidFrom != nil {
		at := in.ValidFrom.UTC()
		in.ValidFrom = &at
	}

	if in.ValidTo != nil {
		at := in.ValidTo.UTC()
		in.ValidTo = &at
	}

	return in
}

func validateGenerateInput(op string, in GenerateInput) error {
	if in.CommandID == uuid.Nil || in.Actor.IsZero() || in.TemplateCode == "" || (!in.AgreementType.IsValid() || in.AgreementType.IsMerchantOnboardingV1()) {
		return cerr.InvalidArgument(fmt.Errorf("%s: command, actor, template and agreement type are required", op))
	}

	if in.RequiredAcceptanceCount < 1 || in.RequiredAcceptanceCount > 20 ||
		!in.GuaranteedLimitCurrency.IsValid() ||
		(in.ValidFrom != nil && in.ValidTo != nil && !in.ValidTo.After(*in.ValidFrom)) {
		return cerr.InvalidArgument(fmt.Errorf("%s: invalid currency, signature count or validity period", op))
	}

	if err := model.ValidateAgreementChange(in.ChangeKind, in.PredecessorID); err != nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	proposal := in.MerchantTerms
	switch in.AgreementType {
	case model.MerchantCooperationAgreementType:
		if in.MerchantProfileID == nil || in.MerchantProfileID.IsZero() || in.BusinessPartnerID != nil ||
			in.GuaranteedLimitMinor != 0 ||
			len(proposal.PlanIDs) == 0 || len(proposal.PlanIDs) > 32 || len(proposal.Channels) == 0 || len(proposal.Channels) > 3 {
			return cerr.InvalidArgument(fmt.Errorf("%s: invalid merchant party or commercial selection", op))
		}

		for i, id := range proposal.PlanIDs {
			if id.IsZero() || (i > 0 && id == proposal.PlanIDs[i-1]) {
				return cerr.InvalidArgument(fmt.Errorf("%s: invalid or duplicate plan id", op))
			}
		}

		for i, channel := range proposal.Channels {
			if !channel.IsValid() || (i > 0 && channel == proposal.Channels[i-1]) {
				return cerr.InvalidArgument(fmt.Errorf("%s: invalid or duplicate channel", op))
			}
		}

		if (proposal.CommissionMinBPS == nil) != (proposal.CommissionMaxBPS == nil) {
			return cerr.InvalidArgument(fmt.Errorf("%s: both or neither commission bounds must be provided", op))
		}

		if proposal.CommissionMinBPS != nil && (proposal.CommissionMinBPS.Validate() != nil ||
			proposal.CommissionMaxBPS.Validate() != nil || *proposal.CommissionMinBPS > *proposal.CommissionMaxBPS) {
			return cerr.InvalidArgument(fmt.Errorf("%s: invalid commission bounds", op))
		}

	case model.OrganizationalCreditGuaranteeAgreementType:
		if in.BusinessPartnerID == nil || in.BusinessPartnerID.IsZero() || in.MerchantProfileID != nil ||
			len(proposal.PlanIDs) != 0 || len(proposal.Channels) != 0 ||
			proposal.CommissionMinBPS != nil || proposal.CommissionMaxBPS != nil ||
			model.ValidatePositiveAmountMinor(in.GuaranteedLimitMinor) != nil {
			return cerr.InvalidArgument(fmt.Errorf("%s: invalid guarantor or guarantee terms", op))
		}
	}

	return nil
}

func (uc *UseCase) reserveGeneration(
	ctx context.Context,
	in GenerateInput,
	fingerprint string,
	facts *model.AgreementPartySnapshot,
	master *masterIssuance,
) (generation, error) {
	out := generation{}
	err := uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		if err := uc.commandReceipts.Lock(ctx, tx, in.CommandID); err != nil {
			return err
		}

		replay, err := uc.loadGenerationReceipt(ctx, tx, in.CommandID, fingerprint)
		if err != nil || replay != nil {
			out.replay = replay
			return err
		}

		q := uc.agreements.Tx(tx)
		draft, err := q.GetGenerationByCommandID(ctx, in.CommandID)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			if facts == nil {
				return nil
			}

			draft, err = uc.createGenerationDraft(
				ctx,
				tx,
				q,
				in,
				fingerprint,
				*facts,
				master,
			)
		}

		if err != nil {
			return err
		}

		if draft.GenerationFingerprint != fingerprint || draft.CreatedBy != in.Actor {
			return idempotencyConflict(errors.New("generation command differs from its reservation"))
		}

		if draft.Status != model.DraftAgreementStatus || draft.DocumentStorageKey != "" {
			return cerr.Conflict(errors.New("generation reservation is not an unissued draft"))
		}

		template, err := q.GetTemplateByID(ctx, draft.TemplateID)
		if err != nil {
			return err
		}

		version, err := q.GetTemplateVersion(ctx, draft.TemplateID, draft.TemplateVersion)
		if err != nil {
			return err
		}

		if !version.IsPublished() || template.AgreementType != draft.AgreementType {
			return cerr.Conflict(errors.New("reserved legal template is not a published agreement template"))
		}

		out.draft, out.template, out.version = draft, template, version
		return nil
	})
	return out, err
}

func (uc *UseCase) createGenerationDraft(
	ctx context.Context,
	tx repo.Tx,
	q repo.AgreementTxQueryer,
	in GenerateInput,
	fingerprint string,
	facts model.AgreementPartySnapshot,
	master *masterIssuance,
) (model.Agreement, error) {
	candidate := model.Agreement{
		AgreementType:           in.AgreementType,
		PartyType:               in.AgreementType.PartyType(),
		MerchantProfileID:       in.MerchantProfileID,
		BusinessPartnerID:       in.BusinessPartnerID,
		GuaranteedLimitCurrency: in.GuaranteedLimitCurrency,
		ValidFrom:               in.ValidFrom,
		ChangeKind:              in.ChangeKind,
		PredecessorID:           in.PredecessorID,
	}
	if err := uc.validateAgreementLineage(ctx, tx, candidate); err != nil {
		return model.Agreement{}, err
	}
	if master != nil && master.fence != nil {
		if err := master.fence(ctx, tx); err != nil {
			return model.Agreement{}, err
		}
	}

	template, err := q.GetTemplateByCode(ctx, in.TemplateCode)
	if err != nil {
		return model.Agreement{}, err
	}

	template, err = q.LockTemplateByID(ctx, template.ID)
	if err != nil {
		return model.Agreement{}, err
	}

	if template.Status != model.ActiveAgreementTemplateStatus || template.CurrentVersion <= 0 || template.AgreementType != in.AgreementType {
		return model.Agreement{}, cerr.Conflict(errors.New("active template does not match agreement type"))
	}

	var party, terms json.RawMessage
	if master == nil {
		party, terms, err = snapshotJSON(ctx, tx, uc.generationSource, in, facts)
	} else {
		party, terms, err = master.snapshotJSON(ctx, tx, facts, uc.clock.Now().UTC())
	}

	if err != nil {
		return model.Agreement{}, err
	}

	return q.Create(ctx, repo.CreateAgreementParams{
		AgreementType:           in.AgreementType,
		TemplateID:              template.ID,
		TemplateVersion:         template.CurrentVersion,
		PartyType:               in.AgreementType.PartyType(),
		Status:                  model.DraftAgreementStatus,
		MerchantProfileID:       in.MerchantProfileID,
		BusinessPartnerID:       in.BusinessPartnerID,
		ChangeKind:              in.ChangeKind,
		PredecessorID:           in.PredecessorID,
		GenerationCommandID:     &in.CommandID,
		GenerationFingerprint:   fingerprint,
		PartySnapshot:           party,
		TermsSnapshot:           terms,
		GuaranteedLimitMinor:    in.GuaranteedLimitMinor,
		GuaranteedLimitCurrency: in.GuaranteedLimitCurrency,
		ValidFrom:               in.ValidFrom,
		ValidTo:                 in.ValidTo,
		RequiredAcceptanceCount: in.RequiredAcceptanceCount,
		CreatedBy:               in.Actor,
		CreatedAt:               uc.clock.Now().UTC(),
	})
}

func (uc *UseCase) loadGenerationReceipt(ctx context.Context, tx repo.Tx, id uuid.UUID, fingerprint string) (*Output, error) {
	saved, err := uc.commandReceipts.Get(ctx, tx, id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	receipt, err := commandreceipt.Decode[generationReceipt](saved, generationOperation, fingerprint)
	if err != nil {
		return nil, err
	}

	out := receipt.Result
	out.Agreement.DocumentStorageKey = receipt.StorageKey
	out.Replayed = true
	return &out, nil
}

func (uc *UseCase) finalizeGeneration(
	ctx context.Context,
	id uuid.UUID,
	fingerprint string,
	reservation generation,
	document storedDocument,
	frozen model.AgreementPartySnapshot,
	merchantVersion int64,
	fence repo.OnboardingApplicationFence,
) (Output, error) {
	var out Output
	err := uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		if err := uc.commandReceipts.Lock(ctx, tx, id); err != nil {
			return err
		}

		replay, err := uc.loadGenerationReceipt(ctx, tx, id, fingerprint)
		if err != nil {
			return err
		}

		if replay != nil {
			out = *replay
			return nil
		}

		if reservation.draft.AgreementType.PartyType() == model.MerchantAgreementPartyType {
			if err := uc.generationSource.RequireCurrentMerchantIssuance(ctx, tx, *reservation.draft.MerchantProfileID, frozen, merchantVersion); err != nil {
				return err
			}
		}

		if fence != nil {
			if err := fence(ctx, tx); err != nil {
				return err
			}
		}
		q := uc.agreements.Tx(tx)
		draft, err := q.LockByID(ctx, reservation.draft.ID)
		if err != nil {
			return err
		}

		snapshotDigest, err := generationSnapshotDigest(generation{draft: draft, template: reservation.template, version: reservation.version})
		if err != nil {
			return err
		}

		if draft.GenerationCommandID == nil || *draft.GenerationCommandID != id ||
			draft.GenerationFingerprint != fingerprint || draft.Status != model.DraftAgreementStatus ||
			draft.DocumentStorageKey != "" || snapshotDigest != document.snapshotDigest {
			return cerr.Conflict(errors.New("generation reservation changed while rendering"))
		}

		// The receipt, version fence, and exact reserved draft may all have
		// waited on locks after the remote check. Use a fresh local instant
		// before publishing the frozen document and writing a new receipt.
		now := uc.clock.Now().UTC()
		if legal := frozen.Counterparty.MerchantLegal; legal != nil &&
			legal.ValidUntil != nil && !now.Before(*legal.ValidUntil) {
			return cerr.Conflict(errors.New("reserved legal evidence expired before issuance"))
		}

		_, err = q.UpdateDocument(ctx, repo.UpdateAgreementDocumentParams{
			ID:                  draft.ID,
			DocumentStorageKey:  document.storageKey,
			DocumentSHA256:      document.sha256,
			DocumentContentType: pdfContentType,
			UpdatedAt:           now,
		})
		if err != nil {
			return err
		}

		pending, err := q.UpdateStatus(
			ctx,
			draft.ID,
			model.PendingAcceptanceAgreementStatus,
			nil,
			now,
		)
		if err != nil {
			return err
		}

		out = Output{Agreement: pending}
		return commandreceipt.Save(
			ctx,
			uc.commandReceipts,
			tx,
			id,
			generationOperation,
			fingerprint,
			generationReceipt{Result: out, StorageKey: document.storageKey},
		)
	})
	return out, err
}
