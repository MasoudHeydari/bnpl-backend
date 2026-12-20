package agreementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const masterConsentOperation = "agreement.merchant_master.acknowledge"

type masterConsentIntent struct {
	Merchant model.ExternalMerchantID
	Profile  model.MerchantProfileID
	Actor    model.SubjectID
	Tenant   model.TenantID
	Context  model.ContextID
	Ack      model.PointTermsAcknowledgment
}

// RecordMerchantMasterConsent records explicit acknowledgment of the exact
// issued Master in the authenticated Merchant-wide workspace. It does not
// sign or activate the Master, admit checkout, or expose a public route.
func (a *MerchantAccess) RecordMerchantMasterConsent(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	commandID uuid.UUID,
	ack model.PointTermsAcknowledgment,
) (model.MerchantMasterConsent, error) {
	const op = "agreementuc.MerchantAccess.RecordMerchantMasterConsent"

	if err := authorizeMerchantWorkspace(ctx, merchantID, permission.AgreementsAcceptMerchant); err != nil {
		return model.MerchantMasterConsent{}, err
	}

	auth, _ := permission.FromContext(ctx)
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return model.MerchantMasterConsent{}, cerr.Forbidden(fmt.Errorf("%s: verified tenant and context are required", op))
	}

	if commandID == uuid.Nil || merchantID.IsZero() || ack.AgreementID.IsZero() || !ack.Accepted {
		return model.MerchantMasterConsent{}, cerr.InvalidArgument(model.ErrPointTermsConsentRequired)
	}

	profile, found, err := a.profileID(ctx, op, merchantID)
	if err != nil {
		return model.MerchantMasterConsent{}, err
	}
	if !found {
		return model.MerchantMasterConsent{}, cerr.ResourceNotFound(fmt.Errorf("%s: merchant profile not found", op))
	}

	intent := masterConsentIntent{Merchant: merchantID, Profile: profile, Actor: auth.SubjectID,
		Tenant: auth.TenantID, Context: auth.ContextID, Ack: ack}
	receipts := a.uc.commandReceipts
	// Confirm that the exact scoped issued PDF can be read and still matches
	// its frozen digest. Object storage I/O never runs in the write transaction.
	var issued model.Agreement
	err = a.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := a.uc.agreements.Conn(conn)
		var lookupErr error
		issued, lookupErr = q.GetByID(ctx, ack.AgreementID)
		return lookupErr
	})
	if err != nil {
		return model.MerchantMasterConsent{}, fmt.Errorf("%s: load issued master: %w", op, err)
	}

	if issued.AgreementType != model.MerchantMasterAgreementType || !merchantPointConsentScope(issued, profile) {
		return model.MerchantMasterConsent{}, cerr.ResourceNotFound(model.ErrPointTermsConsentRequired)
	}

	frozen, err := issued.PointContractingParty(auth.SubjectID)
	if err != nil {
		return model.MerchantMasterConsent{}, pointConsentError(err)
	}

	saved, found, err := commandreceipt.Read[model.MerchantMasterConsent](
		ctx, a.pool, receipts, commandID, masterConsentOperation, intent,
	)
	if err != nil || found {
		return saved, err
	}

	if _, err := issued.PreparePointTermsConsent(ack, profile, auth.SubjectID, a.uc.clock.Now(), nil, nil); err != nil {
		return model.MerchantMasterConsent{}, pointConsentError(err)
	}

	if _, err := a.uc.readIssuedDocument(ctx, op, issued); err != nil {
		return model.MerchantMasterConsent{}, err
	}

	merchantVersion, err := a.uc.generationSource.RevalidateMerchantLegalEvidence(
		ctx, GenerateInput{AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &profile}, frozen,
	)
	if err != nil {
		return model.MerchantMasterConsent{}, err
	}

	result, _, err := commandreceipt.RunInPool(
		ctx, a.pool, receipts, commandID, masterConsentOperation, intent,
		func(ctx context.Context, tx repo.Tx) (model.MerchantMasterConsent, error) {
			if err := a.uc.generationSource.RequireCurrentMerchantIssuance(ctx, tx, profile, frozen, merchantVersion); err != nil {
				return model.MerchantMasterConsent{}, err
			}

			q := a.uc.agreements.Tx(tx)
			draft, err := a.PreparePointTermsConsentTx(ctx, tx, nil, merchantID, ack)
			if err != nil {
				return model.MerchantMasterConsent{}, err
			}

			if draft.MerchantProfileID != profile || !draft.AcceptancePointID.IsZero() || !draft.MasterAgreementID.IsZero() {
				return model.MerchantMasterConsent{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
			}

			receipt := model.MerchantMasterConsent{
				CommandID: commandID, Agreement: draft.Agreement, MerchantProfileID: draft.MerchantProfileID,
				Actor: draft.Actor, Tenant: auth.TenantID, Context: auth.ContextID,
				AcknowledgedAt: draft.AcknowledgedAt.Truncate(time.Microsecond),
			}

			if err := q.AppendMerchantMasterConsent(ctx, receipt); err != nil {
				return model.MerchantMasterConsent{}, err
			}

			return receipt, nil
		},
	)
	if err != nil {
		return model.MerchantMasterConsent{}, fmt.Errorf("%s: record acknowledgment: %w", op, err)
	}

	return result, nil
}

func pointConsentError(err error) error {
	if errors.Is(err, model.ErrPointConsentActorMismatch) {
		return cerr.Forbidden(err)
	}

	return cerr.Conflict(err)
}
