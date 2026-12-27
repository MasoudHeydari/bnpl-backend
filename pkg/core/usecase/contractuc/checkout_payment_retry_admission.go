package contractuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// A fresh replacement is a new payment instruction, never recovery of the
// old instruction. Resolve reference evidence outside the write transaction.
type checkoutRetryAdmission struct {
	profile    model.CustomerProfile
	allocation model.CheckoutDecisionAllocation
	evidence   extmerchant.AdmissionEvidence
	err        error
}

func (uc *UseCase) prepareCheckoutRetryAdmission(ctx context.Context, contract model.Contract) (checkoutRetryAdmission, error) {
	var candidate checkoutRetryAdmission
	var outlet model.MerchantOutlet
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profileQ := uc.customerProfile.Conn(conn)
		profile, err := profileQ.GetByID(ctx, contract.CustomerID)
		if err != nil {
			return err
		}

		allocationQ := uc.checkoutDecisionAllocation.Conn(conn)
		allocation, err := allocationQ.GetByDecisionID(ctx, contract.DecisionID)
		if err != nil {
			return err
		}

		candidate.profile = profile
		candidate.allocation = allocation
		outlet, candidate.err = uc.merchantAdmission.OutletForPreflight(ctx, conn, allocation)
		return nil
	})
	if err != nil {
		return checkoutRetryAdmission{}, err
	}

	if candidate.err == nil {
		candidate.evidence, candidate.err = uc.merchantAdmission.Preflight(ctx, outlet, candidate.allocation.PurchaseChannel)
	}

	return candidate, nil
}

func (uc *UseCase) validateCheckoutRetryAdmission(ctx context.Context, tx repo.Tx, contract model.Contract, admission checkoutRetryAdmission) error {
	const op = "contractuc.UseCase.validateCheckoutRetryAdmission"
	if admission.err != nil {
		return admission.err
	}

	profileQ := uc.customerProfile.Tx(tx)
	profile, err := profileQ.LockByExternalSubjectID(ctx, admission.profile.ExternalSubjectID)
	if err != nil {
		return err
	}

	if profile.ID != contract.CustomerID || profile.CreditOwnerID != contract.CreditOwnerID || profile.Status != model.ActiveCustomerStatus {
		return cerr.Conflict(fmt.Errorf("%s: checkout customer is no longer eligible", op))
	}

	allocation := admission.allocation
	if allocation.DecisionID != contract.DecisionID || allocation.CustomerID != contract.CustomerID || allocation.MerchantProfileID != contract.MerchantProfileID || allocation.Currency != contract.Currency || allocation.CreditKind != contract.CreditKind || allocation.RequestedAmountMinor != contract.RequestedAmountMinor || allocation.ApprovedFinancedAmountMinor != contract.ApprovedFinancedAmountMinor || allocation.PurchaseChannel != contract.PurchaseChannel {
		return cerr.Conflict(fmt.Errorf("%s: frozen checkout allocation no longer matches contract", op))
	}

	if err := uc.newCreditUsageGuard.AssertNewCreditAllowed(ctx, tx, profile.ID, contract.Currency, uc.clock.Now().UTC()); err != nil {
		return err
	}

	guaranteeID, err := uc.newCreditUsageGuard.ResolveGuaranteeForCheckout(ctx, tx, profile.ID, contract.Currency, uc.clock.Now().UTC())
	if err != nil {
		return err
	}

	if !model.SameOptionalAgreementID(contract.GuaranteeAgreementID, guaranteeID) {
		return cerr.Conflict(fmt.Errorf("%s: checkout sponsor agreement no longer governs retry", op))
	}

	merchant, err := uc.merchantAdmission.RequireCurrent(ctx, tx, allocation, admission.evidence)
	if err != nil {
		return err
	}

	if err := uc.requireOriginationEnabledJurisdiction(op, merchant.Jurisdiction); err != nil {
		return err
	}

	if contract.PurchaseChannel == model.PaymentLinkPurchaseChannel {
		sessionQ := uc.checkoutSession.Tx(tx)
		session, err := sessionQ.LockByContractID(ctx, contract.ID)
		if err != nil {
			return err
		}

		if session.MerchantPaymentLinkID == nil || allocation.MerchantOutletID == nil || session.DecisionID == nil || *session.DecisionID != contract.DecisionID || session.CustomerID == nil || *session.CustomerID != contract.CustomerID {
			return invalidPaymentLinkCommitment()
		}

		if err := uc.paymentLinkAdmission.CheckUsableForAllocation(ctx, tx, *session.MerchantPaymentLinkID, merchant, *allocation.MerchantOutletID); err != nil {
			return err
		}
	}

	creditQ := uc.creditAccount.Tx(tx)
	account, err := creditQ.LockByID(ctx, contract.CreditAccountID)
	if err != nil {
		return err
	}

	if account.CreditOwnerID != contract.CreditOwnerID || account.Currency != contract.Currency || account.CreditKind != contract.CreditKind {
		return creditAccountNotUsableForContractError()
	}

	return validateFinalCheckoutCredit(ctx, creditQ, allocation, account, contract.CreditKind, uc.clock.Now().UTC())
}
