package contractuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// PointContractReview is the local first-contract assessment. It does not
// reserve credit, authorize origination or mean the settlement destination is usable.
type PointContractReview struct {
	DecisionSource model.PointCheckoutDecisionSource
	CreditAccount  model.CreditAccountID
	ActivationMode checkout.ActivationMode
	PayableNow     uint64
}

// PointContractReviewInput supplies the exact previously prepared checkout.
// Subject is authenticated by the trusted caller, never taken from a wire DTO.
type PointContractReviewInput struct {
	Checkout   model.PointCheckoutSource
	DecisionID model.DecisionID
	Subject    model.ExternalSubjectID
}

type PointContractReviewSources struct {
	Agreements  *agreementuc.UseCase
	Annex       agreementuc.PointAnnexDraftSources
	ReadChannel PointChannelReader
}

// ReviewPointCheckoutContract refreshes Customer and Merchant evidence outside
// the transaction, then checks the existing decision, governing documents,
// installments and Shared Credit under lock. It writes no contract or payment.
func (uc *UseCase) ReviewPointCheckoutContract(
	ctx context.Context,
	sources PointContractReviewSources,
	input PointContractReviewInput,
) (PointContractReview, error) {
	const op = "contractuc.UseCase.ReviewPointCheckoutContract"

	if input.Subject.IsZero() || input.Checkout.CustomerID.IsZero() || input.DecisionID.IsZero() {
		return PointContractReview{}, cerr.InvalidArgument(fmt.Errorf("%s: exact checkout, buyer and decision are required", op))
	}

	if sources.Agreements == nil || sources.Annex.Points == nil || sources.ReadChannel == nil {
		return PointContractReview{}, cerr.InternalError(fmt.Errorf("%s: point contract sources are required", op))
	}

	buyer, point, err := uc.pointContractReviewParties(ctx, sources.Annex.Points, input)
	if err != nil {
		return PointContractReview{}, err
	}

	channel, err := uc.PreflightNewPointCommitment(
		ctx,
		sources.ReadChannel,
		input.Checkout,
		buyer,
		point,
	)
	if err != nil {
		return PointContractReview{}, err
	}

	var result PointContractReview
	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					review, err := uc.reviewPointCheckoutContractTx(
						ctx,
						tx,
						sources,
						input,
						buyer,
						channel,
					)
					if err != nil {
						return err
					}

					result = review

					return nil
				},
			)
		},
	)
	if err != nil {
		return PointContractReview{}, fmt.Errorf("%s: %w", op, err)
	}

	return result, nil
}

func (uc *UseCase) pointContractReviewParties(
	ctx context.Context,
	points repo.MerchantAcceptancePoint,
	input PointContractReviewInput,
) (model.CustomerProfile, model.MerchantAcceptancePoint, error) {
	var buyer model.CustomerProfile
	var point model.MerchantAcceptancePoint
	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			profilesQ := uc.customerProfile.Conn(conn)
			found, err := profilesQ.GetByExternalSubjectID(ctx, input.Subject)
			if err != nil {
				return err
			}

			if found.ID != input.Checkout.CustomerID {
				return checkoutDecisionDoesNotBelongToCustomerError(fmt.Errorf("point checkout belongs to another customer"))
			}

			pointsQ := points.Conn(conn)
			stored, err := pointsQ.GetByID(ctx, input.Checkout.MerchantProfileID, input.Checkout.AcceptancePointID)
			if err != nil {
				return err
			}

			buyer, point = found, stored

			return nil
		},
	)
	return buyer, point, err
}

func (uc *UseCase) reviewPointCheckoutContractTx(
	ctx context.Context,
	tx repo.Tx,
	sources PointContractReviewSources,
	input PointContractReviewInput,
	verified model.CustomerProfile,
	channel model.SalesChannelSnapshot,
) (PointContractReview, error) {
	err := uc.managedRuntime.FenceMembership(ctx, tx)
	if err != nil {
		return PointContractReview{}, err
	}

	err = uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, input.Subject)
	if err != nil {
		return PointContractReview{}, err
	}

	profilesQ := uc.customerProfile.Tx(tx)
	buyer, err := profilesQ.LockByExternalSubjectID(ctx, input.Subject)
	if err != nil {
		return PointContractReview{}, err
	}

	if buyer.ID != verified.ID || buyer.ExternalCustomerID != verified.ExternalCustomerID ||
		buyer.CreditOwnerID != verified.CreditOwnerID || !buyer.IsActive() {
		return PointContractReview{}, extcustomer.VerifiedEvidenceRequired()
	}

	checkoutsQ := uc.checkoutSession.Tx(tx)
	pointQ, ok := checkoutsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return PointContractReview{}, cerr.InternalError(fmt.Errorf("point checkout review storage unavailable"))
	}

	current, err := pointQ.LockBoundPointCheckoutDecision(ctx, input.Checkout)
	if err != nil {
		return PointContractReview{}, err
	}

	if current.IsZero() || current != input.DecisionID {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("decision is not bound to this checkout generation"))
	}

	decisionsQ := uc.decision.Tx(tx)
	decision, err := decisionsQ.GetByID(ctx, current)
	if err != nil {
		return PointContractReview{}, err
	}

	if decision.Type != model.ContractApprovalDecisionType ||
		(decision.Outcome != model.ApprovedDecisionOutcome && decision.Outcome != model.ConditionalDecisionOutcome) {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("point checkout decision does not allow a contract"))
	}

	binding, err := pointQ.GetPointCheckoutDecisionSource(ctx, current)
	if err != nil {
		return PointContractReview{}, err
	}

	if binding.DecisionID != current || binding.Checkout != input.Checkout {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("point decision binding differs from checkout"))
	}

	evidence, err := sources.Agreements.LockPointCheckoutEvidence(ctx, tx, pointQ, sources.Annex, input.Checkout)
	if err != nil {
		return PointContractReview{}, err
	}

	pointsQ := sources.Annex.Points.Tx(tx)
	point, err := pointsQ.GetByID(ctx, input.Checkout.MerchantProfileID, input.Checkout.AcceptancePointID)
	if err != nil {
		return PointContractReview{}, err
	}

	if err := point.ValidateCurrentSalesChannel(channel); err != nil {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("verified sales channel differs from checkout point: %w", err))
	}

	allocationsQ := uc.checkoutDecisionAllocation.Tx(tx)
	allocation, err := allocationsQ.LockByDecisionID(ctx, current)
	if err != nil {
		return PointContractReview{}, err
	}

	if !matchesPointContractTerms(binding, evidence, allocation) {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("point decision allocation no longer matches exact accepted terms"))
	}

	merchantsQ := uc.merchantProfile.Tx(tx)
	merchant, err := merchantsQ.GetByID(ctx, input.Checkout.MerchantProfileID)
	if err != nil {
		return PointContractReview{}, err
	}

	if !merchant.Status.IsActive() {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("point contract merchant profile is not active"))
	}

	err = uc.requireOriginationEnabledJurisdiction("contractuc.ReviewPointCheckoutContract", merchant.Jurisdiction)
	if err != nil {
		return PointContractReview{}, err
	}

	return uc.reviewPointContractCredit(ctx, tx, decision, binding, allocation)
}

func matchesPointContractTerms(
	binding model.PointCheckoutDecisionSource,
	evidence agreementuc.PointCheckoutEvidence,
	allocation model.CheckoutDecisionAllocation,
) bool {
	offer := evidence.Offer
	return !binding.DecisionID.IsZero() && !binding.PlanVersionID.IsZero() &&
		binding.Checkout == offer.Source &&
		binding.PlanVersionID == offer.PlanVersionID &&
		binding.MasterConsentCommandID == evidence.Legal.MasterConsentCommandID &&
		binding.AnnexConsentCommandID == evidence.Legal.AnnexConsentCommandID &&
		allocation.DecisionID == binding.DecisionID &&
		allocation.CustomerID == binding.Checkout.CustomerID &&
		allocation.MerchantProfileID == binding.Checkout.MerchantProfileID &&
		allocation.MerchantOutletID == nil && allocation.PurchaseChannel == model.PaymentLinkPurchaseChannel &&
		allocation.PurchaseSourceID == binding.Checkout.PaymentLinkVersionID.UUID() &&
		allocation.FinancingPlanID == offer.PlanID && allocation.FinancingPlanVersionID == offer.PlanVersionID &&
		allocation.FinancingPlanCode == offer.PlanCode && allocation.InstallmentCount == offer.InstallmentCount &&
		allocation.InitialPaymentRequired == offer.InitialPaymentRequired && allocation.Currency == offer.Currency &&
		allocation.AgreementID == offer.Annex.ID && allocation.AgreementTemplateID == offer.Annex.TemplateID &&
		allocation.AgreementTemplateVersion == offer.Annex.TemplateVersion
}

func (uc *UseCase) reviewPointContractCredit(
	ctx context.Context,
	tx repo.Tx,
	decision model.Decision,
	binding model.PointCheckoutDecisionSource,
	allocation model.CheckoutDecisionAllocation,
) (PointContractReview, error) {
	selected, err := uc.managedRuntime.HistoricalCheckoutForDecision(ctx, tx, uc.checkoutPolicies, decision)
	if err != nil {
		return PointContractReview{}, err
	}

	now := uc.clock.Now().UTC()
	err = validateAllocationForContract(binding.Checkout.CustomerID, allocation, now)
	if err != nil {
		return PointContractReview{}, err
	}

	err = uc.newCreditUsageGuard.AssertNewCreditAllowed(
		ctx,
		tx,
		allocation.CustomerID,
		allocation.Currency,
		now,
	)
	if err != nil {
		return PointContractReview{}, err
	}

	guaranteeID, err := uc.newCreditUsageGuard.ResolveGuaranteeForCheckout(
		ctx,
		tx,
		allocation.CustomerID,
		allocation.Currency,
		now,
	)
	if err != nil {
		return PointContractReview{}, err
	}

	if !model.SameOptionalAgreementID(allocation.GuaranteeAgreementID, guaranteeID) {
		return PointContractReview{}, cerr.Conflict(fmt.Errorf("point decision sponsor agreement changed"))
	}

	installmentsQ := uc.installment.Tx(tx)
	installments, err := installmentsQ.LockByDecisionID(ctx, decision.ID)
	if err != nil {
		return PointContractReview{}, err
	}

	err = validateOfferedInstallmentsForContract(installments)
	if err != nil {
		return PointContractReview{}, err
	}

	err = validateInstallmentSchedule(
		installments,
		allocation.InstallmentCount,
		allocation.ApprovedFinancedAmountMinor,
	)
	if err != nil {
		return PointContractReview{}, err
	}

	first, ok := firstInstallment(installments)
	if !ok {
		return PointContractReview{}, cerr.InternalError(fmt.Errorf("first point installment is missing"))
	}

	chargesQ := uc.installmentCharge.Tx(tx)
	cash, err := validateCashObligations(ctx, chargesQ, installments)
	if err != nil {
		return PointContractReview{}, err
	}

	accountQ := uc.creditAccount.Tx(tx)
	account, err := lockCheckoutCreditAccount(
		ctx,
		accountQ,
		allocation.CustomerID,
		allocation.Currency,
		allocation.CreditKind,
	)
	if err != nil {
		return PointContractReview{}, err
	}

	err = validateFinalCheckoutCredit(
		ctx,
		accountQ,
		allocation,
		account,
		selected.Terms().CreditKind,
		uc.clock.Now().UTC(),
	)
	if err != nil {
		return PointContractReview{}, err
	}

	plan, err := buildContractPlan(selected, allocation, first)
	if err != nil {
		return PointContractReview{}, err
	}

	var payable uint64
	switch plan.ActivationMode {
	case checkout.ActivationAfterInitialPayment:
		payable = cash[first.ID]
		if !plan.InitialPaymentRequired || payable == 0 {
			return PointContractReview{}, cerr.Conflict(fmt.Errorf("point initial payment does not match frozen checkout policy"))
		}

	case checkout.ActivationAfterMerchantFunding:
		if plan.InitialPaymentRequired {
			return PointContractReview{}, cerr.Conflict(fmt.Errorf("point merchant funding cannot request an initial payment"))
		}

	default:
		return PointContractReview{}, cerr.InternalError(fmt.Errorf("unsupported point contract activation mode"))
	}

	return PointContractReview{
		DecisionSource: binding, CreditAccount: account.ID, ActivationMode: plan.ActivationMode,
		PayableNow: payable,
	}, nil
}
