package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/businessrule"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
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
	Kind                   model.CreditKind
	Available              bool
	Reason                 *CreditKindPreviewReason
	RepaymentPlan          model.RepaymentPlanKind
	InstallmentCount       int
	RemainingAmountMinor   uint64
	SpendableAmountMinor   uint64
}

var previewCreditKinds = []model.CreditKind{
	model.PayInInstallmentsCreditKind,
	model.PayNextMonthCreditKind,
}

// buildCreditKindsPreview evaluates both supported credit kinds read-only.
// It never creates Decisions, Contracts, or claims exposure. Installment
// repayment-plan metadata reflects the customer's governing Checkout Policy
// (assignment or catalog default). Launch business-rule mismatches (for
// example ordinary four-installment upfront checkout) are reported unavailable.
func (uc *UseCase) buildCreditKindsPreview(
	ctx context.Context,
	session model.CheckoutSession,
) ([]CreditKindPreview, error) {
	const op = "checkoutsessionuc.UseCase.buildCreditKindsPreview"

	previews := make([]CreditKindPreview, 0, len(previewCreditKinds))

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantQ := uc.merchantProfile.Conn(conn)
		customerQ := uc.customerProfile.Conn(conn)
		installmentQ := uc.installment.Conn(conn)

		var (
			ownerID         model.CreditOwnerID
			hasCustomer     bool
			customerBlocked *CreditKindPreviewReason
		)

		if session.CustomerID != nil && !session.CustomerID.IsZero() {
			profile, profileErr := customerQ.GetByID(ctx, *session.CustomerID)
			if profileErr != nil {
				return fmt.Errorf("%s: load customer profile: %w", op, profileErr)
			}

			ownerID = profile.CreditOwnerID
			hasCustomer = true

			if !profile.IsActive() {
				customerBlocked = &CreditKindPreviewReason{
					Code:       "CUSTOMER_NOT_ACTIVE",
					MessageKey: "error.customer_profile_not_active",
				}
			}
		}

		now := uc.clock.Now().UTC()

		// Customer-wide due/overdue obligations block every credit kind, matching
		// Decision's AssertNewCreditAllowed due predicate (now >= DueAt).
		if hasCustomer && customerBlocked == nil {
			dueUnpaid, dueErr := installmentQ.ListDueUnpaidByCustomerID(ctx, *session.CustomerID, now)
			if dueErr != nil {
				return fmt.Errorf("%s: list due unpaid installments: %w", op, dueErr)
			}

			personBlocked, err := installmentQ.HasDueUnpaidForCreditOwner(ctx, *session.CustomerID, now)
			if err != nil {
				return fmt.Errorf("%s: check due installments for legal person: %w", op, err)
			}

			blocked := len(dueUnpaid) > 0 || personBlocked
			if blocked {
				customerBlocked = &CreditKindPreviewReason{
					Code:       "NEW_CREDIT_USAGE_RESTRICTED",
					MessageKey: "error.collections_new_credit_usage_restricted",
				}
			}
		}

		// The credit scope gate blocks every credit kind (suspended, pending,
		// or terminating membership). Checked on the same connection read.
		if hasCustomer && customerBlocked == nil {
			allowed, _, gateErr := uc.purchaseGate.PurchaseAllowedOnConn(ctx, conn, ownerID)
			if gateErr != nil {
				return fmt.Errorf("%s: purchase gate: %w", op, gateErr)
			}

			if !allowed {
				customerBlocked = &CreditKindPreviewReason{
					Code:       "CREDIT_PURCHASE_NOT_ALLOWED",
					MessageKey: "error.credit_purchase_not_allowed",
				}
			}
		}

		var outletBlocked *CreditKindPreviewReason
		if !session.MerchantOutletID.IsZero() {
			outletQ := uc.merchantOutlet.Conn(conn)
			outlet, outletErr := outletQ.GetByID(ctx, session.MerchantOutletID)
			if outletErr != nil {
				return fmt.Errorf("%s: load merchant outlet: %w", op, outletErr)
			}

			if outlet.Status != model.ActiveOutletStatus {
				outletBlocked = &CreditKindPreviewReason{
					Code:       "MERCHANT_OUTLET_NOT_ACTIVE",
					MessageKey: "error.merchant_outlet_not_active",
				}
			}
		}

		_ = merchantQ

		for _, kind := range previewCreditKinds {
			preview := CreditKindPreview{Kind: kind}

			if !hasCustomer {
				preview.Reason = &CreditKindPreviewReason{
					Code:       "CUSTOMER_NOT_RESOLVED",
					MessageKey: "error.customer_not_found",
				}
				previews = append(previews, preview)

				continue
			}

			if outletBlocked != nil {
				reason := *outletBlocked
				preview.Reason = &reason
				previews = append(previews, preview)

				continue
			}

			if customerBlocked != nil {
				reason := *customerBlocked
				preview.Reason = &reason
				previews = append(previews, preview)

				continue
			}

			policyErr := conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				fenceErr := uc.managedRuntime.FenceMembership(ctx, tx)
				if fenceErr != nil {
					return fenceErr
				}

				_, _, currentErr := uc.managedRuntime.CurrentCheckout(
					ctx,
					tx,
					kind,
					session.Currency,
					session.RequestedAmountMinor,
					ownerID,
					session.MerchantProfileID,
				)

				return currentErr
			})

			if errors.Is(policyErr, dynamicpolicy.ErrNotConfigured) {
				preview.Reason = &CreditKindPreviewReason{Code: "POLICY_NOT_CONFIGURED", MessageKey: "error.credit_kind_not_enabled"}
				previews = append(previews, preview)
				continue
			}
			if policyErr != nil {
				return fmt.Errorf("%s: resolve policy for %s: %w", op, kind, policyErr)
			}

			// Managed checkout config lists financing_plan_codes only. Until this
			// preview path wires CurrentCheckoutWithPlan, installment labels come
			// from the compiled registry for the kind (same codes the fixture
			// seeds). Decision origination already freezes the resolved plan.
			selected, selectedErr := uc.checkoutPolicies.ForCreditKind(kind)
			if selectedErr != nil {
				preview.Reason = &CreditKindPreviewReason{
					Code:       "POLICY_NOT_CONFIGURED",
					MessageKey: "error.credit_kind_not_enabled",
				}
				previews = append(previews, preview)

				continue
			}

			terms := selected.Terms()
			preview.InstallmentCount = terms.InstallmentCount

			plan, ok, planErr := checkout.RepaymentPlan(terms)
			if planErr != nil {
				return fmt.Errorf("%s: repayment plan for %s: %w", op, kind, planErr)
			}

			if ok {
				preview.RepaymentPlan = plan
			}

			if err := businessrule.Active().ValidatePolicyTerms(terms); err != nil {
				preview.Reason = &CreditKindPreviewReason{
					Code:       "CHECKOUT_UPFRONT_PAYMENT_UNAVAILABLE",
					MessageKey: "error.checkout_upfront_payment_unavailable",
				}
				previews = append(previews, preview)

				continue
			}

			creditAccountQ := uc.creditAccount.Conn(conn)
			if model.EffectiveCreditKind(kind) == model.PayNextMonthCreditKind {
				cutoff, cutoffErr := jalali.StartOfFollowingTehranMonth(now)
				if cutoffErr != nil {
					return fmt.Errorf("%s: monthly cycle cutoff: %w", op, cutoffErr)
				}

				blocked, cycleErr := creditAccountQ.HasUnpaidMonthlyCycleBefore(
					ctx, *session.CustomerID, session.Currency, cutoff,
				)
				if cycleErr != nil {
					return fmt.Errorf("%s: monthly cycle check: %w", op, cycleErr)
				}

				if blocked {
					preview.Reason = &CreditKindPreviewReason{
						Code:       "MONTHLY_PREVIOUS_CYCLE_UNPAID",
						MessageKey: "error.monthly_previous_cycle_unpaid",
					}
					previews = append(previews, preview)

					continue
				}
			}

			account, err := creditAccountQ.GetByCustomerIDCurrencyAndKind(
				ctx, *session.CustomerID, session.Currency, kind,
			)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					preview.Reason = &CreditKindPreviewReason{
						Code:       "CREDIT_NOT_ASSIGNED",
						MessageKey: "error.credit_not_assigned",
					}
					previews = append(previews, preview)

					continue
				}

				return fmt.Errorf("%s: load credit account for %s: %w", op, kind, err)
			}

			if !account.IsUsableAt(now) {
				preview.Reason = &CreditKindPreviewReason{
					Code:       "CREDIT_ACCOUNT_UNUSABLE",
					MessageKey: "error.credit_account_unusable",
				}
				previews = append(previews, preview)

				continue
			}

			remaining := account.AvailableAmountMinor()
			preview.RemainingAmountMinor = remaining
			preview.SpendableAmountMinor = remaining

			if remaining < session.RequestedAmountMinor {
				preview.Reason = &CreditKindPreviewReason{
					Code:       "INSUFFICIENT_AVAILABLE_CREDIT",
					MessageKey: "error.insufficient_available_credit",
				}
				previews = append(previews, preview)

				continue
			}

			preview.Available = true
			previews = append(previews, preview)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return previews, nil
}
