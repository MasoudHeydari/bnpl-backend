package decisionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RevalidateCheckoutOfferInput identifies a persisted checkout Decision whose
// offer must be checked against current mutable customer/merchant/credit state.
type RevalidateCheckoutOfferInput struct {
	// DecisionID is the Decision currently linked to the CheckoutSession.
	DecisionID model.DecisionID
}

// RevalidateCheckoutOfferOutput reports whether the persisted offer can still
// be honored without changing customer-facing material terms.
//
// StillHonorable means Confirm may proceed with the existing Decision. When
// false, CheckoutSession must bump evaluation_generation and Create a fresh
// Decision through the normal pipeline (current policy assignment).
type RevalidateCheckoutOfferOutput struct {
	// StillHonorable is true when current state still supports the persisted
	// financed/upfront terms under the Decision's policy snapshot.
	StillHonorable bool
}

func (i RevalidateCheckoutOfferInput) validate() error {
	const op = "decisionuc.RevalidateCheckoutOfferInput.validate"

	if i.DecisionID.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: decision_id is required", op))
	}

	return nil
}

// RevalidateCheckoutOffer re-runs the Decision eligibility/financing pipeline
// against current mutable state using the persisted Decision's PolicyID /
// PolicyVersion and the allocation's Checkout Business Rule id/version.
//
// It never persists a Decision, never consults today's Active() business rule
// or the active policy assignment for the existing offer, and never treats a
// raw available-credit change alone as a material change. A build-time rule
// selection change therefore cannot rewrite an already-valid Decision.
func (uc *UseCase) RevalidateCheckoutOffer(
	ctx context.Context,
	input RevalidateCheckoutOfferInput,
) (RevalidateCheckoutOfferOutput, error) {
	const op = "decisionuc.UseCase.RevalidateCheckoutOffer"

	if err := input.validate(); err != nil {
		return RevalidateCheckoutOfferOutput{}, err
	}

	now := uc.clock.Now().UTC()
	var output RevalidateCheckoutOfferOutput
	var invalidReason string

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			decisionQ := uc.decision.Tx(tx)
			allocationQ := uc.checkoutDecisionAllocation.Tx(tx)
			customerProfileQ := uc.customerProfile.Tx(tx)
			creditAccountQ := uc.creditAccount.Tx(tx)
			merchantProfileQ := uc.merchantProfile.Tx(tx)
			merchantOutletQ := uc.merchantOutlet.Tx(tx)
			financingPlanQ := uc.financingPlan.Tx(tx)

			decision, err := decisionQ.GetByID(ctx, input.DecisionID)
			if err != nil {
				return fmt.Errorf("%s: load decision: %w", op, err)
			}

			if decision.ExpiresAt != nil && !decision.ExpiresAt.After(now) {
				output.StillHonorable = false
				invalidReason = offerInvalidReasonExpired

				return nil
			}

			if !outcomeCreatesInstallmentOffer(decision.Outcome) {
				output.StillHonorable = false
				invalidReason = offerInvalidReasonNoOffer

				return nil
			}

			allocation, err := allocationQ.GetByDecisionID(ctx, decision.ID)
			if err != nil {
				return fmt.Errorf("%s: load allocation: %w", op, err)
			}

			selectedPolicy, err := uc.resolveCheckoutDecisionPolicy(ctx, tx, decision)
			if err != nil {
				return err
			}

			originalRule, ruleErr := businessrule.Resolve(
				allocation.BusinessRuleID,
				allocation.BusinessRuleVersion,
			)
			if ruleErr != nil {
				return cerr.InternalError(fmt.Errorf(
					"%s: resolve persisted checkout business rule: %w",
					op,
					ruleErr,
				))
			}

			if err := originalRule.ValidatePolicyTerms(selectedPolicy.Terms()); err != nil {
				return cerr.InternalError(fmt.Errorf(
					"%s: persisted policy incompatible with original business rule: %w",
					op,
					err,
				))
			}

			if guardErr := uc.newCreditUsageGuard.AssertNewCreditAllowed(
				ctx,
				tx,
				allocation.CustomerID,
				allocation.Currency,
				now,
			); guardErr != nil {
				if cerr.IsCode(guardErr, cerr.CodeConflict) {
					output.StillHonorable = false
					invalidReason = offerInvalidReasonNewCreditRestricted

					return nil
				}

				return guardErr
			}

			if guarantees, ok := uc.newCreditUsageGuard.(purchasegate.GuaranteeEvidenceResolver); ok {
				guaranteeID, err := guarantees.ResolveGuaranteeForCheckout(
					ctx,
					tx,
					allocation.CustomerID,
					allocation.Currency,
					now,
				)
				if err != nil {
					if cerr.IsCode(err, cerr.CodeConflict) {
						invalidReason = offerInvalidReasonNewCreditRestricted
						return nil
					}

					return err
				}

				if !model.SameOptionalAgreementID(allocation.GuaranteeAgreementID, guaranteeID) {
					invalidReason = offerInvalidReasonAgreementChanged
					return nil
				}
			}

			customerProfile, err := customerProfileQ.LockByID(ctx, allocation.CustomerID)
			if err != nil {
				return fmt.Errorf("%s: lock customer profile: %w", op, err)
			}

			merchantProfile, err := merchantProfileQ.GetByID(ctx, allocation.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			currentPlan, err := financingPlanQ.GetByID(ctx, allocation.FinancingPlanID)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					invalidReason = offerInvalidReasonNewCreditRestricted
					return nil
				}

				return err
			}

			currentVersion, err := merchantadmission.CheckPlanVersion(ctx, financingPlanQ, currentPlan, allocation)
			if err != nil {
				if errors.Is(err, merchantadmission.ErrDenied) {
					invalidReason = offerInvalidReasonNewCreditRestricted
					return nil
				}

				return err
			}

			// Confirm must re-check Phase 3 plan + channel eligibility and the
			// frozen cooperation agreement identity against the allocation —
			// not merely "some effective agreement remains".
			gatesOK, gateReason, gateErr := uc.frozenOriginationGatesStillHonorable(
				ctx,
				tx,
				allocation,
				currentVersion,
				now,
			)
			if gateErr != nil {
				return gateErr
			}

			if !gatesOK {
				output.StillHonorable = false
				invalidReason = gateReason
				if invalidReason == "" {
					invalidReason = offerInvalidReasonNewCreditRestricted
				}

				return nil
			}

			var outletProfile *model.MerchantOutlet
			if allocation.MerchantOutletID != nil && !allocation.MerchantOutletID.IsZero() {
				loadedOutlet, outletErr := merchantOutletQ.GetByID(ctx, *allocation.MerchantOutletID)
				if outletErr != nil {
					return fmt.Errorf("%s: load merchant outlet: %w", op, outletErr)
				}

				if profileErr := merchantadmission.CheckLocalOutlet(merchantProfile, loadedOutlet); profileErr != nil {
					if !errors.Is(profileErr, merchantadmission.ErrDenied) {
						return profileErr
					}

					invalidReason = offerInvalidReasonNewCreditRestricted
					return nil
				}

				outletProfile = &loadedOutlet
			} else {
				invalidReason = offerInvalidReasonNewCreditRestricted
				return nil
			}

			creditAccount, hasCreditAccount, err := loadCurrentCreditAccount(
				ctx,
				creditAccountQ,
				customerProfile.ID,
				allocation.Currency,
				now,
				model.EffectiveCreditKind(selectedPolicy.Terms().CreditKind),
			)
			if err != nil {
				return fmt.Errorf("%s: load credit account: %w", op, err)
			}

			if model.EffectiveCreditKind(selectedPolicy.Terms().CreditKind) == model.PayNextMonthCreditKind {
				blocked, lookupErr := previousMonthlyCycleUnpaid(
					ctx, creditAccountQ, customerProfile.ID, allocation.Currency, now,
				)
				if lookupErr != nil {
					return lookupErr
				}

				if blocked {
					output.StillHonorable = false
					invalidReason = offerInvalidReasonNewCreditRestricted
					return nil
				}
			}

			_, financing := evaluateCheckoutTerms(
				selectedPolicy,
				now,
				allocation.RequestedAmountMinor,
				allocation.Currency,
				customerProfile,
				merchantProfile,
				outletProfile,
				creditAccount,
				hasCreditAccount,
			)

			output.StillHonorable = materialOfferTermsMatch(allocation, financing)
			if !output.StillHonorable {
				invalidReason = offerInvalidReasonTermsChanged
			}

			return nil
		})
	})
	if err != nil {
		return RevalidateCheckoutOfferOutput{}, err
	}

	if !output.StillHonorable {
		if invalidReason == offerInvalidReasonExpired {
			uc.observer.OfferExpired(ctx, input.DecisionID)
		} else {
			uc.observer.OfferInvalidated(ctx, input.DecisionID, invalidReason)
		}
	}

	return output, nil
}

// Stable reason codes reported to Observer.OfferInvalidated.
const (
	offerInvalidReasonExpired             = "offer_expired"
	offerInvalidReasonNoOffer             = "no_installment_offer"
	offerInvalidReasonNewCreditRestricted = "new_credit_restricted"
	offerInvalidReasonTermsChanged        = "material_terms_changed"
	offerInvalidReasonAgreementChanged    = "cooperation_agreement_changed"
)
