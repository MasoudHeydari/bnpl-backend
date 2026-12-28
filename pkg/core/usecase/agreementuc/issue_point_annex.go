package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	pointAnnexIssueOperation          = "agreement.point_annex.issue.v1"
	automaticPointAnnexIssueOperation = "agreement.point_annex.auto_issue.v1"
)

type IssuePointAnnexInput struct {
	CommandID uuid.UUID
	DraftID   model.AgreementID
}

// IssuePointAnnex publishes the exact reserved document to pending acceptance.
// It never accepts or activates the Annex or the Acceptance Point.
func (uc *UseCase) IssuePointAnnex(ctx context.Context, sources PointAnnexDraftSources, in IssuePointAnnexInput) (Output, error) {
	const op = "agreementuc.UseCase.IssuePointAnnex"

	if uc.environment != model.DevelopmentRuntimeEnvironment && uc.environment != model.TestRuntimeEnvironment {
		return Output{}, cerr.ResourceNotFound(fmt.Errorf("%s: not enabled", op))
	}

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return Output{}, cerr.Unauthorized(fmt.Errorf("%s: administrator identity required", op))
	}

	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.AgreementsManageAny) {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: scoped agreement management is required", op))
	}

	return uc.issuePointAnnex(ctx, sources, in, auth, nil, nil)
}

// issuePointAnnex uses the same legal/provider checks for operator and system
// issuance. The system path requires a scoped, immutable automatic reservation.
func (uc *UseCase) issuePointAnnex(ctx context.Context, sources PointAnnexDraftSources, in IssuePointAnnexInput, auth permission.AuthContext, scope *model.MerchantProfileID, fence repo.OnboardingApplicationFence) (Output, error) {
	const op = "agreementuc.UseCase.issuePointAnnex"
	operation := pointAnnexIssueOperation
	if scope != nil {
		operation = automaticPointAnnexIssueOperation
	}

	if in.CommandID == uuid.Nil || in.DraftID.IsZero() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: command and exact draft required", op))
	}

	if sources.Points == nil || sources.Plans == nil || sources.Policies == nil {
		return Output{}, cerr.InternalError(fmt.Errorf("%s: point, plan and policy sources are required", op))
	}

	intent := struct {
		Input   IssuePointAnnexInput
		Actor   model.SubjectID
		Tenant  model.TenantID
		Context model.ContextID
	}{in, auth.SubjectID, auth.TenantID, auth.ContextID}
	receipt, found, err := commandreceipt.Read[generationReceipt](ctx, uc.pool, uc.commandReceipts, in.CommandID, operation, intent)
	if err != nil || found {
		receipt.Result.Replayed = found
		receipt.Result.Agreement.DocumentStorageKey = receipt.StorageKey
		return receipt.Result, err
	}

	var reservation generation
	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		var snapshotErr error
		reservation, snapshotErr = uc.lockPointAnnexIssuance(ctx, tx, sources, in.DraftID)
		if snapshotErr != nil {
			return snapshotErr
		}
		if scope != nil {
			return uc.requireAutomaticAnnexReservation(ctx, tx, reservation.draft, *scope)
		}
		return nil
	})
	if err != nil {
		return Output{}, err
	}

	var frozen model.AgreementPartySnapshot
	if json.Unmarshal(reservation.draft.PartySnapshot, &frozen) != nil || frozen.Validate() != nil ||
		frozen.Counterparty.MerchantLegal == nil || frozen.Counterparty.MerchantLegal.Kind != "individual" {
		return Output{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	generationInput := GenerateInput{
		AgreementType: model.AcceptancePointCommercialAnnexAgreementType, MerchantProfileID: reservation.draft.MerchantProfileID,
	}
	if _, err := uc.generationSource.RevalidateMerchantLegalEvidence(ctx, generationInput, frozen); err != nil {
		return Output{}, err
	}

	document, err := uc.renderAndStore(ctx, reservation)
	if err != nil {
		return Output{}, err
	}

	merchantVersion, err := uc.generationSource.RevalidateMerchantLegalEvidence(ctx, generationInput, frozen)
	if err != nil {
		return Output{}, err
	}

	receipt, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (generationReceipt, error) {
			if err := uc.generationSource.RequireCurrentMerchantIssuance(
				ctx, tx, *reservation.draft.MerchantProfileID, frozen, merchantVersion,
			); err != nil {
				return generationReceipt{}, err
			}

			current, err := uc.lockPointAnnexIssuance(ctx, tx, sources, in.DraftID)
			if err != nil {
				return generationReceipt{}, err
			}

			if scope != nil {
				if err := uc.requireAutomaticAnnexReservation(ctx, tx, current.draft, *scope); err != nil {
					return generationReceipt{}, err
				}
			}

			if fence != nil {
				if err := fence(ctx, tx); err != nil {
					return generationReceipt{}, err
				}
			}
			digest, err := generationSnapshotDigest(current)
			if err != nil {
				return generationReceipt{}, err
			}

			now := uc.clock.Now().UTC()
			legal := frozen.Counterparty.MerchantLegal
			if digest != document.snapshotDigest || (legal.ValidUntil != nil && !now.Before(*legal.ValidUntil)) {
				return generationReceipt{}, cerr.Conflict(model.ErrPointTermsNotCovered)
			}

			agreementsQ := uc.agreements.Tx(tx)
			issued, err := completePointAnnexIssue(ctx, agreementsQ, current.draft, document, now)
			return generationReceipt{Result: issued, StorageKey: issued.Agreement.DocumentStorageKey}, err
		},
	)
	receipt.Result.Replayed = replayed
	receipt.Result.Agreement.DocumentStorageKey = receipt.StorageKey
	return receipt.Result, err
}

func (uc *UseCase) lockPointAnnexIssuance(
	ctx context.Context, tx repo.Tx, sources PointAnnexDraftSources, draftID model.AgreementID,
) (generation, error) {
	reservation, _, _, err := uc.lockPointAnnexEvidence(ctx, tx, sources, draftID, model.DraftAgreementStatus)
	return reservation, err
}

func (uc *UseCase) lockPointAnnexEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointAnnexDraftSources,
	draftID model.AgreementID,
	expected model.AgreementStatus,
) (generation, model.MerchantAcceptancePoint, model.Agreement, error) {
	q := uc.agreements.Tx(tx)
	candidate, err := q.GetByID(ctx, draftID)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	if !pointAnnexWithStatus(candidate, expected) {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	profileQ := uc.merchantProfiles.Tx(tx)
	profile, err := profileQ.LockByID(ctx, *candidate.MerchantProfileID)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	if !profile.Status.IsValid() || profile.Status.IsTerminal() ||
		profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	master, err := q.LockByID(ctx, *candidate.MasterAgreementID)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	draft, err := q.LockByID(ctx, draftID)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	if !pointAnnexWithStatus(draft, expected) || *draft.MerchantProfileID != profile.ID || *draft.MasterAgreementID != master.ID ||
		*draft.AcceptancePointID != *candidate.AcceptancePointID {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	draftParty, draftErr := decodeSnapshot(draft.PartySnapshot)
	masterParty, masterErr := decodeSnapshot(master.PartySnapshot)
	if draftErr != nil || masterErr != nil || !reflect.DeepEqual(draftParty, masterParty) {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	var frozen pointAnnexDraftSnapshot
	if json.Unmarshal(draft.TermsSnapshot, &frozen) != nil || frozen.Validate() != nil || frozen.ApprovalRevision < 1 || len(frozen.Rows) != 1 {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, profile.ID, *draft.AcceptancePointID)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	// Re-evaluate the original offer shape without mutating its issued state.
	offerShape := draft
	offerShape.Status = model.DraftAgreementStatus
	offerShape.DocumentSHA256, offerShape.DocumentStorageKey = "", ""
	row := frozen.Rows[0]
	scope := model.PointEligibilityScope{
		MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: row.PlanID, PlanVersionID: row.PlanVersionID,
	}
	liveTerms, err := pointAnnexDraftTerms(
		ctx,
		tx,
		sources,
		pointQ,
		ReservePointAnnexDraftInput{Scope: scope, ExpectedApproval: frozen.ApprovalRevision},
		offerShape,
		point,
		master,
		uc.clock.Now().UTC(),
	)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	if liveTerms.Currency != draft.GuaranteedLimitCurrency || !reflect.DeepEqual(liveTerms, frozen) {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	template, err := q.GetTemplateByID(ctx, draft.TemplateID)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	version, err := q.GetTemplateVersion(ctx, draft.TemplateID, draft.TemplateVersion)
	if err != nil {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, err
	}

	if !version.IsPublished() || template.AgreementType != draft.AgreementType {
		return generation{}, model.MerchantAcceptancePoint{}, model.Agreement{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	return generation{draft: draft, template: template, version: version}, point, master, nil
}

func pointAnnexWithStatus(draft model.Agreement, expected model.AgreementStatus) bool {
	return draft.AgreementType == model.AcceptancePointCommercialAnnexAgreementType &&
		draft.PartyType == model.MerchantAgreementPartyType && draft.Status == expected &&
		draft.MerchantProfileID != nil && draft.AcceptancePointID != nil && draft.MasterAgreementID != nil &&
		draft.GoverningSince == nil && draft.SupersededAt == nil &&
		((expected == model.DraftAgreementStatus && draft.DocumentSHA256 == "" && draft.DocumentStorageKey == "") ||
			(expected == model.PendingAcceptanceAgreementStatus && len(draft.DocumentSHA256) == 64 && draft.DocumentStorageKey != ""))
}

func completePointAnnexIssue(
	ctx context.Context, q repo.AgreementTxQueryer, draft model.Agreement, document storedDocument, now time.Time,
) (Output, error) {
	_, err := q.UpdateDocument(ctx, repo.UpdateAgreementDocumentParams{
		ID: draft.ID, DocumentStorageKey: document.storageKey, DocumentSHA256: document.sha256,
		DocumentContentType: pdfContentType, UpdatedAt: now,
	})
	if err != nil {
		return Output{}, err
	}

	pending, err := q.UpdateStatus(ctx, draft.ID, model.PendingAcceptanceAgreementStatus, nil, now)
	return Output{Agreement: pending}, err
}
