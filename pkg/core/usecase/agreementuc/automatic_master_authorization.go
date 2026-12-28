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

const automaticMasterAuthorizationOperation = "agreement.merchant_master.auto_policy_authorization.v1"

// automaticMasterAuthorization binds the already checked policy decision to
// the exact consent and immutable legal document. It is not consent or an
// activation result. The database checks this evidence before the status change;
// the authorization and actual activation commit or roll back together.
type automaticMasterAuthorization struct {
	AgreementID         model.AgreementID         `json:"agreement_id"`
	MerchantProfileID   model.MerchantProfileID   `json:"merchant_profile_id"`
	DecisionID          model.DecisionID          `json:"decision_id"`
	ConsentCommandID    uuid.UUID                 `json:"consent_command_id"`
	ActivationCommandID uuid.UUID                 `json:"activation_command_id"`
	GenerationCommandID uuid.UUID                 `json:"generation_command_id"`
	TemplateID          model.AgreementTemplateID `json:"template_id"`
	TemplateVersion     int                       `json:"template_version"`
	DocumentSHA256      string                    `json:"document_sha256"`
	Actor               model.SubjectID           `json:"actor_subject_id"`
	Tenant              model.TenantID            `json:"tenant_id"`
	Context             model.ContextID           `json:"context_id"`
	MerchantVersion     int64                     `json:"merchant_version"`
}

func (uc *UseCase) saveAutomaticMasterAuthorization(
	ctx context.Context,
	tx repo.Tx,
	master model.Agreement,
	in ActivateMerchantMasterInput,
	decision model.Decision,
	auth permission.AuthContext,
	merchantVersion int64,
) error {
	const op = "agreementuc.UseCase.saveAutomaticMasterAuthorization"

	if master.MerchantProfileID == nil || master.GenerationCommandID == nil ||
		*master.GenerationCommandID != automaticMasterCommandID(*master.MerchantProfileID) ||
		decision.ID.IsZero() || decision.ActorType != model.SystemDecisionActorType ||
		decision.ActorID == nil || *decision.ActorID != auth.SubjectID.UUID() || merchantVersion <= 0 {
		return cerr.InternalError(fmt.Errorf("%s: invalid automatic policy authority", op))
	}

	evidence := automaticMasterAuthorization{
		AgreementID: master.ID, MerchantProfileID: *master.MerchantProfileID,
		DecisionID: decision.ID, ConsentCommandID: in.ConsentCommandID, ActivationCommandID: in.CommandID,
		GenerationCommandID: *master.GenerationCommandID, TemplateID: master.TemplateID,
		TemplateVersion: master.TemplateVersion, DocumentSHA256: master.DocumentSHA256,
		Actor: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID, MerchantVersion: merchantVersion,
	}
	fingerprint, err := commandreceipt.Fingerprint(evidence)
	if err != nil {
		return fmt.Errorf("%s: fingerprint policy authorization: %w", op, err)
	}

	// The unique immutable decision ID provides the indexed audit evidence
	// lookup for the SQL guard. The enclosing activation command remains the
	// idempotency owner and records its result only after the actual transition.
	return commandreceipt.Save(
		ctx,
		uc.commandReceipts,
		tx,
		decision.ID.UUID(),
		automaticMasterAuthorizationOperation,
		fingerprint,
		evidence,
	)
}
