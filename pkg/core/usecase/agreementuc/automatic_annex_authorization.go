package agreementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const automaticAnnexAuthorizationOperation = "agreement.point_annex.auto_policy_authorization.v1"

// automaticAnnexAuthorization links the exact accepted Annex to its approved
// Point, initial reservation, fresh legal evidence and system decision. It is
// committed atomically with activation, never as a speculative success.
type automaticAnnexAuthorization struct {
	Reservation          automaticAnnexReservation `json:"reservation"`
	ReservationReceiptID uuid.UUID                 `json:"reservation_receipt_id"`
	DecisionID           model.DecisionID          `json:"decision_id"`
	ConsentCommandID     uuid.UUID                 `json:"consent_command_id"`
	ActivationCommandID  uuid.UUID                 `json:"activation_command_id"`
	DocumentSHA256       string                    `json:"document_sha256"`
	Actor                model.SubjectID           `json:"actor_subject_id"`
	Tenant               model.TenantID            `json:"tenant_id"`
	Context              model.ContextID           `json:"context_id"`
	MerchantVersion      int64                     `json:"merchant_version"`
}

func (uc *UseCase) saveAutomaticAnnexAuthorization(ctx context.Context, tx repo.Tx, annex model.Agreement, in ActivatePointAnnexInput, decision model.Decision, auth permission.AuthContext, merchantVersion int64) error {
	const op = "agreementuc.UseCase.saveAutomaticAnnexAuthorization"
	if decision.ID.IsZero() || decision.ActorType != model.SystemDecisionActorType || decision.ActorID == nil || *decision.ActorID != auth.SubjectID.UUID() || merchantVersion < 1 || auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return cerr.InternalError(fmt.Errorf("%s: invalid system authority", op))
	}
	reservation, err := annexReservationEvidence(annex)
	if err != nil {
		return err
	}
	evidence := automaticAnnexAuthorization{Reservation: reservation, ReservationReceiptID: automaticAnnexReservationID(annex.ID), DecisionID: decision.ID, ConsentCommandID: in.ConsentCommandID, ActivationCommandID: in.CommandID, DocumentSHA256: annex.DocumentSHA256, Actor: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID, MerchantVersion: merchantVersion}
	fingerprint, err := commandreceipt.Fingerprint(evidence)
	if err != nil {
		return fmt.Errorf("%s: fingerprint: %w", op, err)
	}
	return commandreceipt.Save(ctx, uc.commandReceipts, tx, decision.ID.UUID(), automaticAnnexAuthorizationOperation, fingerprint, evidence)
}
