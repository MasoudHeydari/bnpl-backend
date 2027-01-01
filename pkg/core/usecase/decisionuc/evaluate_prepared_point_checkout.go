package decisionuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// PointEvaluationSources are the existing transaction-scoped point and legal readers.
type PointEvaluationSources struct {
	Checkout   repo.CheckoutSession
	Agreements *agreementuc.UseCase
	Annex      agreementuc.PointAnnexDraftSources
}

// PointEvaluationInput identifies a prepared checkout and the fresh Customer
// Reference observation from the authenticated subject. It is never a wire DTO.
type PointEvaluationInput struct {
	Source    model.PointCheckoutSource
	Subject   model.ExternalSubjectID
	Verified  extcustomer.ResolveBySubjectOutput
	Kind      model.CreditKind
	Selection model.PointActivationPlanSelection
	// ExplicitSelection consumes the observed generation even for the same
	// plan. Confirmation and recovery never set this flag.
	ExplicitSelection bool
}

// PointEvaluation is an internal eligibility assessment, not a Decision,
// checkout confirmation or permission to spend.
type PointEvaluation struct {
	Policy      policy.Ref
	Plan        model.CheckoutFinancingPlanFreeze
	Eligibility checkout.EligibilityResult
	Financing   checkout.FinancingResult
}

func (uc *UseCase) EvaluatePreparedPointCheckout(
	ctx context.Context,
	sources PointEvaluationSources,
	input PointEvaluationInput,
) (PointEvaluation, error) {
	const op = "decisionuc.UseCase.EvaluatePreparedPointCheckout"

	err := validatePointEvaluationInput(op, sources, input)
	if err != nil {
		return PointEvaluation{}, err
	}

	var output PointEvaluation
	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					result, err := uc.evaluatePreparedPointCheckoutTx(ctx, tx, sources, input)
					if err != nil {
						return err
					}

					output = result

					return nil
				},
			)
		},
	)
	if err != nil {
		return PointEvaluation{}, fmt.Errorf("%s: %w", op, err)
	}

	return output, nil
}

func (uc *UseCase) evaluatePreparedPointCheckoutTx(
	ctx context.Context,
	tx repo.Tx,
	sources PointEvaluationSources,
	input PointEvaluationInput,
) (PointEvaluation, error) {
	buyer, err := uc.lockVerifiedPointBuyer(ctx, tx, input)
	if err != nil {
		return PointEvaluation{}, err
	}

	checkoutsQ := sources.Checkout.Tx(tx)
	pointCheckoutQ, ok := checkoutsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return PointEvaluation{}, fmt.Errorf("point checkout evaluation storage unavailable")
	}

	var state pointDecisionEvaluationState
	return uc.evaluateLockedPointCheckout(
		ctx,
		tx,
		sources,
		input,
		buyer,
		pointCheckoutQ,
		&state,
	)
}

func validatePointEvaluationInput(op string, sources PointEvaluationSources, input PointEvaluationInput) error {
	if input.Subject.IsZero() || !input.Kind.IsValid() || input.Verified.ExternalCustomerID.IsZero() ||
		input.Verified.Status != extcustomer.ActiveStatus || input.Verified.NationalCode == nil || input.Source.CustomerID.IsZero() {
		return extcustomer.VerifiedEvidenceRequired()
	}

	if sources.Checkout == nil || sources.Agreements == nil {
		return cerr.InternalError(fmt.Errorf("%s: point evaluation dependencies are required", op))
	}

	return nil
}

func (uc *UseCase) lockVerifiedPointBuyer(
	ctx context.Context,
	tx repo.Tx,
	input PointEvaluationInput,
) (model.CustomerProfile, error) {
	err := uc.managedRuntime.FenceMembership(ctx, tx)
	if err != nil {
		return model.CustomerProfile{}, err
	}

	err = uc.newCreditUsageGuard.LockCreditOwnerForCheckout(ctx, tx, input.Subject)
	if err != nil {
		return model.CustomerProfile{}, err
	}

	profilesQ := uc.customerProfile.Tx(tx)
	buyer, err := profilesQ.LockByExternalSubjectID(ctx, input.Subject)
	if err != nil {
		return model.CustomerProfile{}, err
	}

	if buyer.ID != input.Source.CustomerID || buyer.ExternalSubjectID != input.Subject ||
		buyer.ExternalCustomerID != input.Verified.ExternalCustomerID || buyer.CreditOwnerID.IsZero() {
		return model.CustomerProfile{}, extcustomer.VerifiedEvidenceRequired()
	}

	matches, err := profilesQ.MatchesNationalCode(ctx, buyer.ID, *input.Verified.NationalCode)
	if err != nil {
		return model.CustomerProfile{}, err
	}

	if !matches {
		return model.CustomerProfile{}, extcustomer.VerifiedEvidenceRequired()
	}

	return buyer, nil
}

// pointOptionFacts shares the owner-fenced, read-only credit observation
// for a single source. Product-specific eligibility is still evaluated using
// its own exact legal terms, credit kind and financing schedule.
type pointOptionFacts struct {
	at             time.Time
	accounts       map[model.CreditKind]pointCreditAccountObservation
	gateRead       bool
	gateErr        error
	monthlyRead    bool
	monthlyBlocked bool
	monthlyErr     error
}

type pointCreditAccountObservation struct {
	account model.CreditAccount
	found   bool
	err     error
}

type pointDecisionEvaluationState struct {
	recordDecision bool
	optionFacts    *pointOptionFacts
	CreditHistory  policymanagementuc.HistoricalEvidence
	Terms          repo.PointCheckoutTerms
	Merchant       model.MerchantProfile
	Policy         checkout.Policy
	Resolution     policymanagementuc.CheckoutFinancingPlanResolution
	Legal          agreementuc.PointCheckoutEvidence
}

func (uc *UseCase) evaluateLockedPointCheckout(
	ctx context.Context,
	tx repo.Tx,
	sources PointEvaluationSources,
	input PointEvaluationInput,
	buyer model.CustomerProfile,
	pointCheckoutQ repo.CheckoutSessionPointTxQueryer,
	state *pointDecisionEvaluationState,
) (PointEvaluation, error) {
	var evidence agreementuc.PointCheckoutEvidence
	var err error
	if input.Selection.IsValid() {
		evidence, err = sources.Agreements.LockPointCheckoutEvidenceForPlan(ctx, tx, pointCheckoutQ, sources.Annex, input.Source, input.Selection)
	} else {
		evidence, err = sources.Agreements.LockPointCheckoutEvidence(ctx, tx, pointCheckoutQ, sources.Annex, input.Source)
	}
	if err != nil {
		return PointEvaluation{}, err
	}

	terms, err := pointCheckoutQ.ReadLockedPointCheckoutTerms(ctx, input.Source)
	if err != nil {
		return PointEvaluation{}, err
	}

	if (terms.PublishedActivationRevision > 0 && !input.Selection.IsValid()) || terms.Currency != evidence.Offer.Currency {
		return PointEvaluation{}, model.ErrPointTermsNotCovered
	}

	pointsQ := sources.Annex.Points.Tx(tx)
	point, err := pointsQ.GetByID(ctx, input.Source.MerchantProfileID, input.Source.AcceptancePointID)
	if err != nil {
		return PointEvaluation{}, err
	}

	merchantQ := uc.merchantProfile.Tx(tx)
	merchant, err := merchantQ.GetByID(ctx, input.Source.MerchantProfileID)
	if err != nil {
		return PointEvaluation{}, err
	}

	err = uc.jurisdictions.RequireOriginationEnabled(merchant.Jurisdiction)
	if err != nil {
		return PointEvaluation{}, err
	}

	plansQ := sources.Annex.Plans.Tx(tx)
	p, resolution, err := uc.managedRuntime.CurrentPointCheckoutWithPlan(
		ctx,
		tx,
		plansQ,
		buyer.CreditOwnerID,
		input.Kind,
		terms.AmountMinor,
		evidence.Offer,
	)
	if err != nil {
		return PointEvaluation{}, err
	}

	state.Terms = terms
	state.Merchant = merchant
	state.Policy = p
	state.Resolution = resolution
	state.Legal = evidence

	return uc.assessPointCredit(
		ctx,
		tx,
		input.Kind,
		terms,
		buyer,
		merchant,
		point,
		p,
		resolution.Freeze,
		state,
	)
}

func (uc *UseCase) assessPointCredit(
	ctx context.Context,
	tx repo.Tx,
	kind model.CreditKind,
	terms repo.PointCheckoutTerms,
	buyer model.CustomerProfile,
	merchant model.MerchantProfile,
	point model.MerchantAcceptancePoint,
	p checkout.Policy,
	freeze model.CheckoutFinancingPlanFreeze,
	state *pointDecisionEvaluationState,
) (PointEvaluation, error) {
	now := uc.clock.Now().UTC()
	shared := state.optionFacts
	if shared != nil {
		if shared.at.IsZero() {
			shared.at = now
			shared.accounts = make(map[model.CreditKind]pointCreditAccountObservation)
		}
		now = shared.at
	}
	accountsQ := uc.creditAccount.Tx(tx)
	var observed pointCreditAccountObservation
	var loaded bool
	if shared != nil {
		observed, loaded = shared.accounts[kind]
	}
	if !loaded {
		observed.account, observed.found, observed.err = loadCurrentCreditAccount(ctx, accountsQ, buyer.ID, terms.Currency, now, kind)
		if shared != nil {
			shared.accounts[kind] = observed
		}
	}
	if observed.err != nil {
		return PointEvaluation{}, observed.err
	}

	var reason string
	var err error
	if state.recordDecision {
		err = uc.newCreditUsageGuard.AssertNewCreditAllowed(ctx, tx, buyer.ID, terms.Currency, now)
	} else if shared != nil && shared.gateRead {
		err = shared.gateErr
	} else {
		err = uc.AssessCheckoutCreditUse(ctx, tx, buyer, terms.Currency, now)
		if shared != nil {
			shared.gateRead, shared.gateErr = true, err
		}
	}

	if err != nil {
		if !cerr.IsCode(err, cerr.CodeConflict) {
			return PointEvaluation{}, err
		}

		state.CreditHistory = policymanagementuc.HistoricalEvidenceFromError(err)
		reason = model.CollectionsDefaultBlocksNewCreditDecisionReason
		if _, scopeBlocked := errors.AsType[*purchasegate.BlockedError](err); scopeBlocked {
			reason = model.CreditScopePurchaseBlockedDecisionReason
		}
	}

	if reason == "" && kind == model.PayNextMonthCreditKind {
		var blocked bool
		var err error
		if shared != nil && shared.monthlyRead {
			blocked, err = shared.monthlyBlocked, shared.monthlyErr
		} else {
			blocked, err = previousMonthlyCycleUnpaid(ctx, accountsQ, buyer.ID, terms.Currency, now)
			if shared != nil {
				shared.monthlyRead, shared.monthlyBlocked, shared.monthlyErr = true, blocked, err
			}
		}
		if err != nil {
			return PointEvaluation{}, err
		}

		if blocked {
			reason = model.MonthlyPreviousCycleUnpaidDecisionReason
		}
	}

	if reason != "" {
		return PointEvaluation{
			Policy: p.Ref(), Plan: freeze,
			Eligibility: checkout.EligibilityResult{Outcome: model.DeniedDecisionOutcome, ReasonCodes: []string{reason}, Jurisdiction: buyer.Jurisdiction},
			Financing:   checkout.FinancingResult{Outcome: model.DeniedDecisionOutcome, ReasonCodes: []string{reason}, Jurisdiction: buyer.Jurisdiction},
		}, nil
	}

	eligibility, financing := checkout.EvaluateTerms(p, checkout.EligibilityInput{
		Now: now, RequestedAmountMinor: terms.AmountMinor, Currency: terms.Currency,
		CustomerProfile: buyer, MerchantProfile: merchant, AcceptancePoint: &point,
		AcceptedPointCurrency:            state.Legal.Offer.Currency,
		PointMaxPurchaseAmountMinor:      min(state.Legal.Offer.AcceptedPurchaseLimits.MaxPurchaseAmountMinor, state.Legal.Offer.CurrentPurchaseLimits.MaxPurchaseAmountMinor),
		PointMaxRepaymentTenureMonths:    min(state.Legal.Offer.AcceptedPurchaseLimits.MaxRepaymentTenureMonths, state.Legal.Offer.CurrentPurchaseLimits.MaxRepaymentTenureMonths),
		PublishedPointActivationRevision: terms.PublishedActivationRevision,
		CreditAccount:                    observed.account, HasCreditAccount: observed.found,
	})

	return PointEvaluation{Policy: p.Ref(), Plan: freeze, Eligibility: eligibility, Financing: financing}, nil
}
