package contractuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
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
	profile  model.CustomerProfile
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

	candidate := candidateAdmission{outlet: outlet, channel: allocation.PurchaseChannel, required: true}
	if allocation.PurchaseChannel == model.PaymentLinkPurchaseChannel {
		if input.CheckoutSessionID.IsZero() || input.ConfirmationAttemptID.IsZero() {
			return candidateAdmission{}, invalidPaymentLinkCommitment()
		}

		sessions := uc.checkoutSession.Conn(conn)
		session, err := sessions.GetByID(ctx, input.CheckoutSessionID)
		if err != nil {
			return candidateAdmission{}, err
		}

		if err := validatePaymentLinkCommitment(session, allocation, input.DecisionID, input.ConfirmationAttemptID); err != nil {
			return candidateAdmission{}, err
		}

		candidate.profile = profile

	}

	return candidate, nil
}

// verifyPaymentLinkCustomer proves the current account and its original
// legal-person binding before a new contract. Neither this read nor Customer
// I/O is needed once a contract for this Decision exists.
func (uc *UseCase) verifyPaymentLinkCustomer(ctx context.Context, profile model.CustomerProfile) error {
	const op = "contractuc.UseCase.verifyPaymentLinkCustomer"

	resolved, err := extcustomer.ResolveVerifiedSubject(ctx, uc.customerSubjectResolver, profile.ExternalSubjectID)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if resolved.ExternalCustomerID != profile.ExternalCustomerID {
		return extcustomer.VerifiedEvidenceRequired()
	}

	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profiles := uc.customerProfile.Conn(conn)
		matched, matchErr := profiles.MatchesNationalCode(ctx, profile.ID, *resolved.NationalCode)
		if matchErr != nil {
			return fmt.Errorf("%s: check immutable person binding: %w", op, matchErr)
		}

		if !matched {
			return extcustomer.VerifiedEvidenceRequired()
		}

		return nil
	})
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

	merchant, err := uc.merchantAdmission.RequireCurrent(ctx, tx, allocation, input.admissionEvidence)
	if err != nil {
		return model.MerchantProfile{}, err
	}

	if allocation.PurchaseChannel == model.PaymentLinkPurchaseChannel {
		if err := validatePaymentLinkCommitment(input.linkSession, allocation, input.DecisionID, input.ConfirmationAttemptID); err != nil {
			return model.MerchantProfile{}, err
		}

		if err := uc.paymentLinkAdmission.CheckUsableForAllocation(
			ctx,
			tx,
			*input.linkSession.MerchantPaymentLinkID,
			merchant,
			*allocation.MerchantOutletID,
		); err != nil {
			return model.MerchantProfile{}, err
		}
	}

	return merchant, nil
}

func validatePaymentLinkCommitment(
	session model.CheckoutSession,
	allocation model.CheckoutDecisionAllocation,
	decisionID model.DecisionID,
	attemptID model.ConfirmationAttemptID,
) error {
	if session.PurchaseChannel != model.PaymentLinkPurchaseChannel ||
		session.Origin != model.InternalCheckoutSessionOrigin ||
		session.Status != model.ConfirmingCheckoutSessionStatus ||
		attemptID.IsZero() || session.ConfirmationAttemptID == nil || *session.ConfirmationAttemptID != attemptID ||
		session.CustomerID == nil || *session.CustomerID != allocation.CustomerID ||
		session.DecisionID == nil || *session.DecisionID != decisionID ||
		session.ContractID != nil || session.MerchantPaymentLinkID == nil || session.MerchantPaymentLinkID.IsZero() ||
		session.MerchantProfileID != allocation.MerchantProfileID ||
		allocation.MerchantOutletID == nil || session.MerchantOutletID != *allocation.MerchantOutletID {
		return invalidPaymentLinkCommitment()
	}

	return nil
}

// lockPaymentLinkCommitment precedes the credit-owner fence, consistently with
// hosted claim/selection. Existing replay is decided before checking current source.
func (uc *UseCase) lockPaymentLinkCommitment(
	ctx context.Context,
	tx repo.Tx,
	input *CreateContractInput,
) error {
	if input.CheckoutSessionID.IsZero() {
		return nil
	}

	// Known replays must not invert Checkout/Contract lock order relative to
	// authoritative payment or expiry. Do not hold Checkout while replaying.
	contracts := uc.contract.Tx(tx)
	_, err := contracts.GetByDecisionID(ctx, input.DecisionID)
	if err == nil {
		return nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return err
	}

	sessions := uc.checkoutSession.Tx(tx)
	session, err := sessions.LockByID(ctx, input.CheckoutSessionID)
	if err != nil {
		return err
	}

	if session.ContractID != nil && !session.ContractID.IsZero() {
		// It linked while we waited; roll back this early Checkout lock.
		return errPaymentLinkCommitmentAlreadyLinked
	}

	input.linkSession = session

	return nil
}
