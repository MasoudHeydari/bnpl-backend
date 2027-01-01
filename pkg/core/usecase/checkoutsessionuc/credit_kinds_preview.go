package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// CreditKindPreviewReason is a merchant-safe, localizable unavailability reason.
type CreditKindPreviewReason struct {
	// Code is a stable machine-readable reason (never an internal stack detail).
	Code string
	// MessageKey is an i18n message key for the public response.
	MessageKey string
}

// CreditKindPreview describes one credit kind without creating a Decision or
// reserving exposure. Used by Hosted GET credit_options.
type CreditKindPreview struct {
	Kind                 model.CreditKind
	Available            bool
	Reason               *CreditKindPreviewReason
	FinancingPlan        model.FinancingPlanPresentation
	InstallmentCount     int
	RemainingAmountMinor uint64
	SpendableAmountMinor uint64
}

// checkoutPreviewKinds enumerates financially enabled registry entries. An
// enabled entry still needs an executable policy and eligible plan to appear
// available for this purchase.
func checkoutPreviewKinds() []model.CreditKind {
	definitions := model.RegisteredCreditKinds()
	kinds := make([]model.CreditKind, 0, len(definitions))
	for _, definition := range definitions {
		if definition.Enabled {
			kinds = append(kinds, definition.Code)
		}
	}

	return kinds
}

// buildCreditKindsPreview uses one advisory snapshot. It creates no
// Decisions, Offers, credit commitments, notifications, or financial RPCs.
func (uc *UseCase) buildCreditKindsPreview(
	ctx context.Context,
	session model.CheckoutSession,
	externalCustomerID model.ExternalCustomerID,
) ([]CreditKindPreview, error) {
	const op = "checkoutsessionuc.UseCase.buildCreditKindsPreview"

	kinds := checkoutPreviewKinds()
	previews := make([]CreditKindPreview, 0, len(kinds))
	if session.CustomerID == nil || session.CustomerID.IsZero() {
		for _, kind := range kinds {
			previews = append(previews, CreditKindPreview{
				Kind: kind,
				Reason: &CreditKindPreviewReason{
					Code:       "CUSTOMER_NOT_RESOLVED",
					MessageKey: "error.customer_not_found",
				},
			})
		}

		return previews, nil
	}

	if !session.PurchaseChannel.IsValid() {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: invalid persisted purchase channel", op))
	}

	now := uc.clock.Now().UTC()
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			customerQ := uc.customerProfile.Tx(tx)
			customer, err := customerQ.GetByExternalCustomerID(ctx, externalCustomerID)
			if err != nil {
				return fmt.Errorf("%s: load customer profile: %w", op, err)
			}

			if err := assertBoundCustomer(session, customer.ID); err != nil {
				return err
			}

			// Only active profiles may see balances on this Hosted surface.
			// A purchase restriction on an active account is different from
			// deactivation of the customer profile itself.
			if !customer.IsActive() {
				for _, kind := range kinds {
					previews = append(previews, CreditKindPreview{
						Kind: kind,
						Reason: &CreditKindPreviewReason{
							Code:       "CUSTOMER_NOT_ACTIVE",
							MessageKey: "error.customer_profile_not_active",
						},
					})
				}

				return nil
			}

			merchantQ := uc.merchantProfile.Tx(tx)
			merchant, err := merchantQ.GetByID(ctx, session.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			var outlet *model.MerchantOutlet
			if !session.MerchantOutletID.IsZero() {
				outletQ := uc.merchantOutlet.Tx(tx)
				value, err := outletQ.GetByID(ctx, session.MerchantOutletID)
				if err != nil {
					return fmt.Errorf("%s: load merchant outlet: %w", op, err)
				}

				outlet = &value
			}

			block, err := uc.previewCustomerCreditBlock(
				ctx,
				tx,
				customer,
				session.Currency,
				now,
			)
			if err != nil {
				return err
			}

			accountQ := uc.creditAccount.Tx(tx)
			facts := checkout.EligibilityInput{
				Now:                  now,
				RequestedAmountMinor: session.RequestedAmountMinor,
				Currency:             session.Currency,
				CustomerProfile:      customer,
				MerchantProfile:      merchant,
				MerchantOutlet:       outlet,
			}
			for _, kind := range kinds {
				preview, err := uc.previewCreditKind(
					ctx,
					tx,
					accountQ,
					session.PurchaseChannel,
					kind,
					facts,
					block,
				)
				if err != nil {
					return err
				}

				previews = append(previews, preview)
			}

			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return previews, nil
}

func (uc *UseCase) previewCustomerCreditBlock(
	ctx context.Context,
	tx repo.Tx,
	customer model.CustomerProfile,
	currency model.Currency,
	now time.Time,
) (*CreditKindPreviewReason, error) {
	const op = "checkoutsessionuc.UseCase.previewCustomerCreditBlock"

	err := uc.decision.AssessCheckoutCreditUse(
		ctx,
		tx,
		customer,
		currency,
		now,
	)
	if err == nil {
		return nil, nil
	}

	var blocked *purchasegate.BlockedError
	if errors.As(err, &blocked) {
		return &CreditKindPreviewReason{
			Code:       "CREDIT_PURCHASE_NOT_ALLOWED",
			MessageKey: "error.credit_purchase_not_allowed",
		}, nil
	}

	if cerr.IsCode(err, cerr.CodeConflict) {
		return &CreditKindPreviewReason{
			Code:       "NEW_CREDIT_USAGE_RESTRICTED",
			MessageKey: "error.collections_new_credit_usage_restricted",
		}, nil
	}

	return nil, fmt.Errorf("%s: assess new credit use: %w", op, err)
}

func (uc *UseCase) previewCreditKind(
	ctx context.Context,
	tx repo.Tx,
	accountQ repo.CreditAccountProductQueryer,
	channel model.PurchaseChannel,
	kind model.CreditKind,
	facts checkout.EligibilityInput,
	block *CreditKindPreviewReason,
) (CreditKindPreview, error) {
	const op = "checkoutsessionuc.UseCase.previewCreditKind"

	preview := CreditKindPreview{Kind: kind}
	account, err := accountQ.GetByCustomerIDCurrencyAndKind(
		ctx,
		facts.CustomerProfile.ID,
		facts.Currency,
		kind,
	)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return preview, fmt.Errorf("%s: load credit account: %w", op, err)
	}

	facts.CreditAccount, facts.HasCreditAccount = account, err == nil
	if facts.HasCreditAccount && account.IsUsableAt(facts.Now) && account.Currency == facts.Currency {
		preview.RemainingAmountMinor = account.AvailableAmountMinor()
	}

	if block != nil {
		preview.Reason = block

		return preview, nil
	}

	if kind == model.PayNextMonthCreditKind {
		blocked, err := purchasegate.PreviousMonthlyCycleUnpaid(
			ctx,
			accountQ,
			facts.CustomerProfile.ID,
			facts.Currency,
			facts.Now,
		)
		if err != nil {
			return preview, fmt.Errorf("%s: check monthly cycle: %w", op, err)
		}

		if blocked {
			preview.Reason = &CreditKindPreviewReason{
				Code:       model.MonthlyPreviousCycleUnpaidDecisionReason,
				MessageKey: "error.monthly_previous_cycle_unpaid",
			}

			return preview, nil
		}
	}

	// Spendable is available product capacity after account-wide restrictions,
	// not a quote or a reservation for this merchant's requested order.
	preview.SpendableAmountMinor = preview.RemainingAmountMinor
	selected, err := uc.decision.PreviewCheckoutFinancingPolicy(
		ctx,
		tx,
		decisionuc.CheckoutFinancingPreviewInput{
			Kind:                 kind,
			Currency:             facts.Currency,
			Amount:               facts.RequestedAmountMinor,
			OwnerID:              facts.CustomerProfile.CreditOwnerID,
			MerchantID:           facts.MerchantProfile.ID,
			Channel:              channel,
			MerchantJurisdiction: facts.MerchantProfile.Jurisdiction,
		},
	)
	if err != nil {
		if !cerr.IsCode(err, cerr.CodeServiceUnavailable) &&
			(policymanagementuc.IsCheckoutFinancingPlanUnavailable(err) || errors.Is(err, dynamicpolicy.ErrDenied)) {
			preview.Reason = &CreditKindPreviewReason{
				Code:       "POLICY_NOT_CONFIGURED",
				MessageKey: "error.credit_kind_not_enabled",
			}

			return preview, nil
		}

		return preview, fmt.Errorf("%s: resolve financing plan: %w", op, err)
	}

	terms := selected.Terms()
	preview.InstallmentCount = terms.InstallmentCount
	preview.FinancingPlan = terms.FinancingPlan
	preview.Reason = checkoutPreviewTermsDenial(terms)
	if preview.Reason != nil {
		return preview, nil
	}

	eligibility, financing := checkout.EvaluateTerms(selected, facts)
	if eligibility.Outcome == model.DeniedDecisionOutcome {
		preview.Reason = checkoutPreviewDenial(eligibility.ReasonCodes)

		return preview, nil
	}

	if financing.Outcome != model.ApprovedDecisionOutcome {
		preview.Reason = checkoutPreviewDenial(financing.ReasonCodes)

		return preview, nil
	}

	err = uc.decision.CheckCheckoutPreviewFees(ctx, tx, policymanagementuc.CustomerFinancingFeeQuery{
		CreditOwnerID:     facts.CustomerProfile.CreditOwnerID,
		MerchantProfileID: facts.MerchantProfile.ID,
		FinancingPlanCode: terms.FinancingPlan.Code,
		InstallmentCount:  terms.InstallmentCount,
	})
	if err != nil {
		return preview, cerr.ServiceUnavailable(fmt.Errorf("%s: resolve customer fee policy: %w", op, err))
	}

	preview.Available = true

	return preview, nil
}

// A terms incompatibility is an advisory product reason, not a GET failure.
func checkoutPreviewTermsDenial(terms checkout.Terms) *CreditKindPreviewReason {
	if err := businessrule.Active().ValidatePolicyTerms(terms); err != nil {
		return &CreditKindPreviewReason{
			Code:       "CHECKOUT_UPFRONT_PAYMENT_UNAVAILABLE",
			MessageKey: "error.checkout_upfront_payment_unavailable",
		}
	}

	return nil
}

func checkoutPreviewDenial(reasons []string) *CreditKindPreviewReason {
	reason := CreditKindPreviewReason{
		Code:       "CREDIT_PURCHASE_NOT_ALLOWED",
		MessageKey: "error.credit_purchase_not_allowed",
	}
	if len(reasons) == 0 {
		return &reason
	}

	switch reasons[0] {
	case model.CreditLimitMissingDecisionReason:
		reason = CreditKindPreviewReason{Code: "CREDIT_NOT_ASSIGNED", MessageKey: "error.credit_not_assigned"}

	case model.CreditLimitNotActiveDecisionReason, model.CreditLimitExpiredDecisionReason:
		reason = CreditKindPreviewReason{Code: "CREDIT_ACCOUNT_UNUSABLE", MessageKey: "error.credit_account_unusable"}

	case model.NoAvailableCreditDecisionReason:
		reason = CreditKindPreviewReason{Code: "INSUFFICIENT_AVAILABLE_CREDIT", MessageKey: "error.insufficient_available_credit"}

	case model.MerchantOutletNotActiveDecisionReason:
		reason = CreditKindPreviewReason{Code: "MERCHANT_OUTLET_NOT_ACTIVE", MessageKey: "error.merchant_outlet_not_active"}
	}

	return &reason
}
