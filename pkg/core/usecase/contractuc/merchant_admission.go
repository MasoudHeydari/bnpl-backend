package contractuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MerchantAdmission refreshes external references before a transaction and
// checks current eligibility under the same transaction as the first Contract.
type MerchantAdmission interface {
	Validate() error
	OutletForPreflight(context.Context, repo.Conn, model.CheckoutDecisionAllocation) (model.MerchantOutlet, error)
	Preflight(context.Context, model.MerchantOutlet, model.PurchaseChannel) (extmerchant.AdmissionEvidence, error)
	RequireCurrent(context.Context, repo.Tx, model.CheckoutDecisionAllocation, extmerchant.AdmissionEvidence) (model.MerchantProfile, error)
}

var _ MerchantAdmission = (*merchantadmission.Guard)(nil)

type candidateAdmission struct {
	outlet   model.MerchantOutlet
	channel  model.PurchaseChannel
	required bool
}

// admissionCandidate knows only how to classify and resolve identifiers for a
// potential first origination. The write transaction classifies again under
// the customer owner fence. No RPC or financial effects happen here.
func (uc *UseCase) admissionCandidate(
	ctx context.Context,
	conn repo.Conn,
	input CreateContractInput,
) (candidateAdmission, error) {
	const op = "contractuc.UseCase.admissionCandidate"

	contractQ := uc.contract.Conn(conn)
	_, err := contractQ.GetByDecisionID(ctx, input.DecisionID)
	if err == nil {
		return candidateAdmission{}, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return candidateAdmission{}, fmt.Errorf("%s: peek existing contract before merchant admission: %w", op, err)
	}

	profileQ := uc.customerProfile.Conn(conn)
	profile, err := profileQ.GetByExternalSubjectID(ctx, input.ExternalSubjectID)
	if err != nil {
		return candidateAdmission{}, err
	}

	allocations := uc.checkoutDecisionAllocation.Conn(conn)
	allocation, err := allocations.GetByDecisionID(ctx, input.DecisionID)
	if err != nil {
		return candidateAdmission{}, err
	}

	if allocation.CustomerID != profile.ID {
		return candidateAdmission{}, checkoutDecisionDoesNotBelongToCustomerError(errors.New("checkout decision belongs to a different customer"))
	}

	if !allocation.PurchaseChannel.IsValid() {
		return candidateAdmission{}, fmt.Errorf("%s: invalid frozen purchase channel: %w", op, merchantadmission.ErrDenied)
	}

	outlet, err := uc.merchantAdmission.OutletForPreflight(ctx, conn, allocation)
	if err != nil {
		return candidateAdmission{}, err
	}

	return candidateAdmission{outlet: outlet, channel: allocation.PurchaseChannel, required: true}, nil
}

// requireMerchantAdmission is called only after existing-contract replay is
// proven absent. A preflight error cannot invalidate an older commitment.
func (uc *UseCase) requireMerchantAdmission(
	ctx context.Context,
	tx repo.Tx,
	input CreateContractInput,
	allocation model.CheckoutDecisionAllocation,
) (model.MerchantProfile, error) {
	if input.admissionErr != nil {
		return model.MerchantProfile{}, input.admissionErr
	}

	guaranteeID, err := uc.newCreditUsageGuard.ResolveGuaranteeForCheckout(
		ctx,
		tx,
		allocation.CustomerID,
		allocation.Currency,
		uc.clock.Now().UTC(),
	)
	if err != nil {
		return model.MerchantProfile{}, err
	}

	if !model.SameOptionalAgreementID(allocation.GuaranteeAgreementID, guaranteeID) {
		return model.MerchantProfile{}, cerr.Conflict(fmt.Errorf("offer sponsor agreement no longer governs new checkout: %w", merchantadmission.ErrDenied))
	}

	return uc.merchantAdmission.RequireCurrent(ctx, tx, allocation, input.admissionEvidence)
}
