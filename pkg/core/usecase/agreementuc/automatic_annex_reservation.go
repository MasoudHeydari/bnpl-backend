package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const automaticAnnexReservationOperation = "agreement.point_annex.auto_reservation_evidence.v1"

// automaticAnnexReservation identifies the exact pre-existing approval and
// template used for system issuance. It grants no commercial authority.
type automaticAnnexReservation struct {
	AgreementID      model.AgreementID           `json:"agreement_id"`
	Scope            model.PointEligibilityScope `json:"scope"`
	MasterID         model.AgreementID           `json:"master_id"`
	ApprovalRevision int64                       `json:"approval_revision"`
	TemplateID       model.AgreementTemplateID   `json:"template_id"`
	TemplateVersion  int                         `json:"template_version"`
	Creator          model.SubjectID             `json:"creator"`
}

func automaticAnnexReservationID(id model.AgreementID) uuid.UUID {
	return uuid.NewSHA1(id.UUID(), []byte("bnpl:onboarding:annex:reservation:v1"))
}

func annexReservationEvidence(annex model.Agreement) (automaticAnnexReservation, error) {
	var terms pointAnnexDraftSnapshot
	if annex.AgreementType != model.AcceptancePointCommercialAnnexAgreementType || annex.MerchantProfileID == nil || annex.AcceptancePointID == nil || annex.MasterAgreementID == nil ||
		annex.TemplateID.IsZero() || annex.TemplateVersion < 1 || annex.CreatedBy.IsZero() || json.Unmarshal(annex.TermsSnapshot, &terms) != nil || terms.Validate() != nil || terms.ApprovalRevision < 1 || len(terms.Rows) != 1 {
		return automaticAnnexReservation{}, cerr.Conflict(model.ErrPointTermsNotCovered)
	}
	row := terms.Rows[0]
	return automaticAnnexReservation{AgreementID: annex.ID, Scope: model.PointEligibilityScope{MerchantProfileID: *annex.MerchantProfileID, AcceptancePointID: *annex.AcceptancePointID, PlanID: row.PlanID, PlanVersionID: row.PlanVersionID}, MasterID: *annex.MasterAgreementID, ApprovalRevision: terms.ApprovalRevision, TemplateID: annex.TemplateID, TemplateVersion: annex.TemplateVersion, Creator: annex.CreatedBy}, nil
}

func (uc *UseCase) saveAutomaticAnnexReservation(ctx context.Context, tx repo.Tx, annex model.Agreement) error {
	evidence, err := annexReservationEvidence(annex)
	if err != nil {
		return err
	}
	fingerprint, err := commandreceipt.Fingerprint(evidence)
	if err != nil {
		return err
	}
	return commandreceipt.Save(ctx, uc.commandReceipts, tx, automaticAnnexReservationID(annex.ID), automaticAnnexReservationOperation, fingerprint, evidence)
}

func (uc *UseCase) requireAutomaticAnnexReservation(ctx context.Context, tx repo.Tx, annex model.Agreement, profileID model.MerchantProfileID) error {
	const op = "agreementuc.UseCase.requireAutomaticAnnexReservation"
	expected, err := annexReservationEvidence(annex)
	if err != nil {
		return err
	}
	if expected.Scope.MerchantProfileID != profileID {
		return cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
	}
	receipt, err := uc.commandReceipts.Get(ctx, tx, automaticAnnexReservationID(annex.ID))
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Conflict(fmt.Errorf("%s: point Annex requires its original issuance workflow", op))
	}
	if err != nil {
		return err
	}
	fingerprint, err := commandreceipt.Fingerprint(expected)
	if err != nil {
		return err
	}
	actual, err := commandreceipt.Decode[automaticAnnexReservation](receipt, automaticAnnexReservationOperation, fingerprint)
	if err != nil || actual != expected {
		return cerr.Conflict(model.ErrPointTermsNotCovered)
	}
	return nil
}
