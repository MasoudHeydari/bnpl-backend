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
	RepaymentPlan        model.RepaymentPlanKind
	InstallmentCount     int
	RemainingAmountMinor uint64
	SpendableAmountMinor uint64
}

var previewCreditKinds = []model.CreditKind{
	model.PayInInstallmentsCreditKind,
	model.PayNextMonthCreditKind,
}

// buildCreditKindsPreview evaluates both supported credit kinds read-only.
// It never creates Decisions, Contracts, or claims exposure. Installment
// repayment-plan metadata reflects the applicable managed Checkout Policy
// and the eligible financing plan for this purchase. Terms incompatible
// with the active launch business rule are reported unavailable.
func (uc *UseCase) buildCreditKindsPreview(
	ctx context.Context,
	session model.CheckoutSession,
) ([]CreditKindPreview, error) {
	const op = "checkoutsessionuc.UseCase.buildCreditKindsPreview"

	previews := make([]CreditKindPreview, 0, len(previewCreditKinds))
	if session.CustomerID == nil || session.CustomerID.IsZero() {
		for _, kind := range previewCreditKinds {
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

	// GetByID is a read-only connection operation. Keep it separate from
	// policy fencing rather than taking a new customer lock in GET.
	var profile model.CustomerProfile
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerQ := uc.customerProfile.Conn(conn)
		var lookupErr error
		profile, lookupErr = customerQ.GetByID(ctx, *session.CustomerID)
		return lookupErr
	})
	if err != nil {
		return nil, fmt.Errorf("%s: load customer profile: %w", op, err)
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := uc.installment.Tx(tx)
			creditAccountQ := uc.creditAccount.Tx(tx)
			channel := session.PurchaseChannel
			if channel == "" {
				channel = model.OnlinePurchaseChannel
			}

			ownerID := profile.CreditOwnerID
			var customerBlocked *CreditKindPreviewReason
			if !profile.IsActive() {
				customerBlocked = &CreditKindPreviewReason{
					Code:       "CUSTOMER_NOT_ACTIVE",
					MessageKey: "error.customer_profile_not_active",
				}
			}

			now := uc.clock.Now().UTC()

			// Customer-wide due/overdue obligations block every credit kind, matching
			// Decision's AssertNewCreditAllowed due predicate (now >= DueAt).
			if customerBlocked == nil {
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
			// or terminating membership). Preview uses a non-locking owner read.
			if customerBlocked == nil {
				assessment, gateErr := uc.purchaseGate.Assess(ctx, tx, ownerID)
				if gateErr != nil {
					return fmt.Errorf("%s: purchase gate: %w", op, gateErr)
				}

				if !assessment.Allowed {
					customerBlocked = &CreditKindPreviewReason{
						Code:       "CREDIT_PURCHASE_NOT_ALLOWED",
						MessageKey: "error.credit_purchase_not_allowed",
					}
				}
			}

			var outletBlocked *CreditKindPreviewReason
			if !session.MerchantOutletID.IsZero() {
				outletQ := uc.merchantOutlet.Tx(tx)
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

			for _, kind := range previewCreditKinds {
				preview := CreditKindPreview{Kind: kind}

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

				selected, policyErr := uc.decision.PreviewCheckoutFinancingPolicy(
					ctx,
					tx,
					decisionuc.CheckoutFinancingPreviewInput{
						Kind:       kind,
						Currency:   session.Currency,
						Amount:     session.RequestedAmountMinor,
						OwnerID:    ownerID,
						MerchantID: session.MerchantProfileID,
						Channel:    channel,
					},
				)
				if policyErr != nil {
					if policymanagementuc.IsCheckoutFinancingPlanUnavailable(policyErr) ||
						errors.Is(policyErr, dynamicpolicy.ErrDenied) {
						preview.Reason = &CreditKindPreviewReason{
							Code:       "POLICY_NOT_CONFIGURED",
							MessageKey: "error.credit_kind_not_enabled",
						}
						previews = append(previews, preview)

						continue
					}

					return fmt.Errorf("%s: resolve policy for %s: %w", op, kind, policyErr)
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

				if model.EffectiveCreditKind(kind) == model.PayNextMonthCreditKind {
					cutoff, cutoffErr := jalali.StartOfFollowingTehranMonth(now)
					if cutoffErr != nil {
						return fmt.Errorf("%s: monthly cycle cutoff: %w", op, cutoffErr)
					}

					blocked, cycleErr := creditAccountQ.HasUnpaidMonthlyCycleBefore(
						ctx,
						*session.CustomerID,
						session.Currency,
						cutoff,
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
					ctx,
					*session.CustomerID,
					session.Currency,
					kind,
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
	})
	if err != nil {
		return nil, err
	}

	return previews, nil
}
