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

// pointContractAssessment carries write inputs obtained under the same locks
// as the review, rather than carrying a review result across transactions.
type pointContractAssessment struct {
	PointContractReview
	allocation           model.CheckoutDecisionAllocation
	plan                 checkout.ContractPlan
	first                model.Installment
	installments         []model.Installment
	owner                model.CreditOwnerID
	activatedDestination *model.SettlementDestinationReference
	activatedEvidence    *agreementuc.PointLinkPublicationEvidence
}

type PointContractReviewSources struct {
	Agreements     *agreementuc.UseCase
	Annex          agreementuc.PointAnnexDraftSources
	ReadChannel    PointChannelReader
	ReadActivation func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope) (model.PointActivationEvidence, error)
}

// ReviewPointCheckoutContract refreshes Customer and Merchant evidence outside
// the transaction, then checks the existing decision, governing documents,
// installments and Shared Credit under lock. It writes no contract or payment.
func (uc *UseCase) ReviewPointCheckoutContract(
	ctx context.Context,
	sources PointContractReviewSources,
	input PointContractReviewInput,
) (PointContractReview, error) {
	var result PointContractReview
	err := uc.withPointContractAssessment(
		ctx,
		sources,
		input,
		nil,
		func(_ context.Context, _ repo.Tx, assessment pointContractAssessment) error {
			result = assessment.PointContractReview

			return nil
		},
	)
	if err != nil {
		return PointContractReview{}, err
	}

	return result, nil
}

// withPointContractAssessment keeps the first-contract write under the same
// fences as the checks. beforeTx is used only by the writer for the additional
// financial admission check; read-only review never requires it.
func (uc *UseCase) withPointContractAssessment(
	ctx context.Context,
	sources PointContractReviewSources,
	input PointContractReviewInput,
	beforeTx func(context.Context, model.SalesChannelSnapshot) error,
	use func(context.Context, repo.Tx, pointContractAssessment) error,
) error {
	const op = "contractuc.UseCase.withPointContractAssessment"

	if input.Subject.IsZero() || input.Checkout.CustomerID.IsZero() || input.DecisionID.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: exact checkout, buyer and decision are required", op))
	}

	if sources.Agreements == nil || sources.Annex.Points == nil || sources.ReadChannel == nil {
		return cerr.InternalError(fmt.Errorf("%s: point contract sources are required", op))
	}

	buyer, point, err := uc.pointContractReviewParties(ctx, sources.Annex.Points, input)
	if err != nil {
		return err
	}

	channel, err := uc.PreflightNewPointCommitment(
		ctx,
		sources.ReadChannel,
		input.Checkout,
		buyer,
		point,
	)
	if err != nil {
		return err
	}

	if beforeTx != nil {
		if err := beforeTx(ctx, channel); err != nil {
			return err
		}
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			assessment, err := uc.reviewPointCheckoutContractTx(
				ctx,
				tx,
				sources,
				input,
				buyer,
				channel,
			)
			if err != nil {
				// A policy or consent change can commit after preflight. Classify
				// the final locked business rejection before the database adapter
				// maps untyped transaction errors to INTERNAL_ERROR.
				return pointLegalAdmissionError(err)
			}

			return pointLegalAdmissionError(use(ctx, tx, assessment))
		})
	})
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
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
) (pointContractAssessment, error) {
	err := uc.managedRuntime.FenceMembership(ctx, tx)
	if err != nil {
		return pointContractAssessment{}, err
	}

	err = uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, input.Subject)
	if err != nil {
		return pointContractAssessment{}, err
	}

	profilesQ := uc.customerProfile.Tx(tx)
	buyer, err := profilesQ.LockByExternalSubjectID(ctx, input.Subject)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if buyer.ID != verified.ID || buyer.ExternalCustomerID != verified.ExternalCustomerID ||
		buyer.CreditOwnerID != verified.CreditOwnerID || !buyer.IsActive() {
		return pointContractAssessment{}, extcustomer.VerifiedEvidenceRequired()
	}

	checkoutsQ := uc.checkoutSession.Tx(tx)
	pointQ, ok := checkoutsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return pointContractAssessment{}, cerr.InternalError(fmt.Errorf("point checkout review storage unavailable"))
	}

	current, err := pointQ.LockBoundPointCheckoutDecision(ctx, input.Checkout)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if current.IsZero() || current != input.DecisionID {
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("decision is not bound to this checkout generation"))
	}

	decisionsQ := uc.decision.Tx(tx)
	decision, err := decisionsQ.GetByID(ctx, current)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if decision.Type != model.ContractApprovalDecisionType ||
		(decision.Outcome != model.ApprovedDecisionOutcome && decision.Outcome != model.ConditionalDecisionOutcome) {
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point checkout decision does not allow a contract"))
	}

	binding, err := pointQ.GetPointCheckoutDecisionSource(ctx, current)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if binding.DecisionID != current || binding.Checkout != input.Checkout {
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point decision binding differs from checkout"))
	}

	evidence, err := sources.Agreements.LockPointCheckoutEvidence(ctx, tx, pointQ, sources.Annex, input.Checkout)
	if err != nil {
		return pointContractAssessment{}, err
	}

	pointsQ := sources.Annex.Points.Tx(tx)
	point, err := pointsQ.GetByID(ctx, input.Checkout.MerchantProfileID, input.Checkout.AcceptancePointID)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if err := point.ValidateCurrentSalesChannel(channel); err != nil {
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("verified sales channel differs from checkout point: %w", err))
	}

	allocationsQ := uc.checkoutDecisionAllocation.Tx(tx)
	allocation, err := allocationsQ.LockByDecisionID(ctx, current)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if !matchesPointContractTerms(binding, evidence, allocation) {
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point decision allocation no longer matches exact accepted terms"))
	}

	merchantsQ := uc.merchantProfile.Tx(tx)
	merchant, err := merchantsQ.GetByID(ctx, input.Checkout.MerchantProfileID)
	if err != nil {
		return pointContractAssessment{}, err
	}

	var activatedDestination *model.SettlementDestinationReference
	var activatedEvidence *agreementuc.PointLinkPublicationEvidence
	if point.Status == model.ActiveAcceptancePointStatus {
		scope := model.MerchantPointPaymentLinkScope{
			MerchantProfileID: merchant.ID, ExternalMerchantID: merchant.ExternalMerchantID, AcceptancePointID: point.ID,
		}
		active, err := sources.Agreements.LockPointLinkPublicationEvidence(
			ctx,
			tx,
			sources.Annex,
			scope,
			sources.ReadActivation,
			model.PointActivationPlanSelection{PlanID: evidence.Offer.PlanID, PlanVersionID: evidence.Offer.PlanVersionID},
		)
		if err != nil {
			return pointContractAssessment{}, err
		}

		activatedDestination = &active.Activation.SettlementDestination
		activatedEvidence = &active
	} else if !merchant.Status.IsActive() {
		// Shadow preparation keeps its original local profile rule.
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point contract merchant profile is not active"))
	}

	err = uc.requireOriginationEnabledJurisdiction("contractuc.ReviewPointCheckoutContract", merchant.Jurisdiction)
	if err != nil {
		return pointContractAssessment{}, err
	}

	assessment, err := uc.reviewPointContractCredit(ctx, tx, decision, binding, allocation)
	if err != nil {
		return pointContractAssessment{}, err
	}

	assessment.owner = buyer.CreditOwnerID

	assessment.activatedDestination = activatedDestination
	assessment.activatedEvidence = activatedEvidence

	return assessment, nil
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
		offer.AllowsPurchase(allocation.RequestedAmountMinor, allocation.CreditKind) &&
		allocation.AgreementID == offer.Annex.ID && allocation.AgreementTemplateID == offer.Annex.TemplateID &&
		allocation.AgreementTemplateVersion == offer.Annex.TemplateVersion
}

func (uc *UseCase) reviewPointContractCredit(
	ctx context.Context,
	tx repo.Tx,
	decision model.Decision,
	binding model.PointCheckoutDecisionSource,
	allocation model.CheckoutDecisionAllocation,
) (pointContractAssessment, error) {
	selected, err := uc.managedRuntime.HistoricalCheckoutForDecision(ctx, tx, uc.checkoutPolicies, decision)
	if err != nil {
		return pointContractAssessment{}, err
	}

	now := uc.clock.Now().UTC()
	err = validateAllocationForContract(binding.Checkout.CustomerID, allocation, now)
	if err != nil {
		return pointContractAssessment{}, err
	}

	err = uc.newCreditUsageGuard.AssertNewCreditAllowed(
		ctx,
		tx,
		allocation.CustomerID,
		allocation.Currency,
		now,
	)
	if err != nil {
		return pointContractAssessment{}, err
	}

	guaranteeID, err := uc.newCreditUsageGuard.ResolveGuaranteeForCheckout(
		ctx,
		tx,
		allocation.CustomerID,
		allocation.Currency,
		now,
	)
	if err != nil {
		return pointContractAssessment{}, err
	}

	if !model.SameOptionalAgreementID(allocation.GuaranteeAgreementID, guaranteeID) {
		return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point decision sponsor agreement changed"))
	}

	installmentsQ := uc.installment.Tx(tx)
	installments, err := installmentsQ.LockByDecisionID(ctx, decision.ID)
	if err != nil {
		return pointContractAssessment{}, err
	}

	err = validateOfferedInstallmentsForContract(installments)
	if err != nil {
		return pointContractAssessment{}, err
	}

	err = validateInstallmentSchedule(
		installments,
		allocation.InstallmentCount,
		allocation.ApprovedFinancedAmountMinor,
	)
	if err != nil {
		return pointContractAssessment{}, err
	}

	first, ok := firstInstallment(installments)
	if !ok {
		return pointContractAssessment{}, cerr.InternalError(fmt.Errorf("first point installment is missing"))
	}

	chargesQ := uc.installmentCharge.Tx(tx)
	cash, err := validateCashObligations(ctx, chargesQ, installments)
	if err != nil {
		return pointContractAssessment{}, err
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
		return pointContractAssessment{}, err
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
		return pointContractAssessment{}, err
	}

	plan, err := buildContractPlan(selected, allocation, first)
	if err != nil {
		return pointContractAssessment{}, err
	}

	var payable uint64
	switch plan.ActivationMode {
	case checkout.ActivationAfterInitialPayment:
		payable = cash[first.ID]
		if !plan.InitialPaymentRequired || payable == 0 {
			return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point initial payment does not match frozen checkout policy"))
		}

	case checkout.ActivationAfterMerchantFunding:
		if plan.InitialPaymentRequired {
			return pointContractAssessment{}, cerr.Conflict(fmt.Errorf("point merchant funding cannot request an initial payment"))
		}

	default:
		return pointContractAssessment{}, cerr.InternalError(fmt.Errorf("unsupported point contract activation mode"))
	}

	return pointContractAssessment{
		PointContractReview: PointContractReview{
			DecisionSource: binding,
			CreditAccount:  account.ID,
			ActivationMode: plan.ActivationMode,
			PayableNow:     payable,
		},
		allocation:   allocation,
		plan:         plan,
		first:        first,
		installments: installments,
	}, nil
}
