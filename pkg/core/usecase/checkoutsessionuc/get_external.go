package checkoutsessionuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetExternal returns the read-only hosted page projection of a customer
// checkout token: merchant display name, amount, evaluation generation,
// credit_options (when the customer is bound), default/selected kinds, the
// prepared offer (only after selection), and the masked phone.
//
// It is strictly read-only aside from projecting already-persisted state. It
// never creates a Decision, binds a customer, increments evaluation_generation,
// sends OTP, creates a Contract, creates a PaymentAttempt, or calls Financial
// Core. Unlinked open sessions past expires_at are projected as expired without writing.
func (uc *UseCase) GetExternal(ctx context.Context, input GetExternalInput) (GetExternalOutput, error) {
	const op = "checkoutsessionuc.UseCase.GetExternal"

	if err := input.validate(); err != nil {
		return GetExternalOutput{}, err
	}

	var (
		output  GetExternalOutput
		session model.CheckoutSession
	)

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			sessionQ := uc.checkoutSession.Conn(conn)
			merchantQ := uc.merchantProfile.Conn(conn)

			found, err := sessionQ.GetByPublicToken(ctx, input.Token)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return checkoutSessionNotFoundError(err)
				}

				return err
			}

			if found.Origin != model.ExternalPartnerCheckoutSessionOrigin {
				return checkoutSessionNotFoundError(
					fmt.Errorf("%s: checkout session origin is %q", op, found.Origin),
				)
			}

			merchant, err := merchantQ.GetByID(ctx, found.MerchantProfileID)
			if err != nil {
				return err
			}

			phone, err := uc.decryptCustomerPhone(found)
			if err != nil {
				return err
			}

			status := projectedCheckoutStatus(found, uc.clock.Now().UTC())

			session = found
			output = GetExternalOutput{
				Token:                found.PublicToken,
				Status:               status,
				MerchantDisplayName:  merchant.DisplayName,
				AmountMinor:          found.RequestedAmountMinor,
				Currency:             found.Currency,
				EvaluationGeneration: found.EvaluationGeneration,
				PreferredCreditKind:  found.PreferredCreditKind,
				SelectedCreditKind:   found.SelectedCreditKind,
				Verification: ExternalVerification{
					Type:        VerificationTypeSMSOTP,
					Destination: MaskCustomerPhone(phone),
				},
				ExpiresAt: found.ExpiresAt,
			}

			return nil
		},
	)
	if err != nil {
		return GetExternalOutput{}, err
	}

	// Revalidate CRS ownership before disclosing credit options or Offer.
	var ownership boundExternalMobileOwnership
	if session.CustomerID != nil && !session.CustomerID.IsZero() {
		ownership, err = uc.revalidateBoundExternalMobileOwnership(ctx, session)
		if err != nil {
			return GetExternalOutput{}, err
		}
	}

	if session.CustomerID != nil && !session.CustomerID.IsZero() &&
		session.Status.AllowsCustomerContinuation() &&
		!session.IsExpiredAt(uc.clock.Now().UTC()) {
		previews, previewErr := uc.buildCreditKindsPreview(ctx, session, ownership.ExternalCustomerID)
		if previewErr != nil {
			return GetExternalOutput{}, previewErr
		}

		options := make([]CreditOption, 0, len(previews))
		for _, preview := range previews {
			option := CreditOption{
				CreditKind:           preview.Kind,
				Available:            preview.Available,
				Reason:               preview.Reason,
				RemainingAmountMinor: preview.RemainingAmountMinor,
				SpendableAmountMinor: preview.SpendableAmountMinor,
				PurchaseAllowed:      preview.Available,
				FinancingPlan:        preview.FinancingPlan,
				InstallmentCount:     preview.InstallmentCount,
			}
			options = append(options, option)

			if preview.Available &&
				session.PreferredCreditKind != "" &&
				preview.Kind == session.PreferredCreditKind {
				output.DefaultCreditKind = session.PreferredCreditKind
			}
		}

		output.CreditOptions = options
	}

	if session.SelectedCreditKind == "" ||
		session.DecisionID == nil ||
		session.DecisionID.IsZero() {
		return output, nil
	}

	offer, projectErr := uc.projectPersistedOffer(ctx, session)
	if projectErr != nil {
		return GetExternalOutput{}, projectErr
	}

	// Hosted External never exposes account-level available credit.
	offer.AvailableCreditMinor = 0
	offer.ExposeAvailableCredit = false
	output.Offer = &offer

	return output, nil
}

// GetExternalInput carries the hosted page read of an external checkout.
type GetExternalInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken
}

// GetExternalOutput is the read-only hosted checkout projection.
//
// After phone bind / before OTP it may show limited purchase metadata and
// credit_options with amounts when the customer is bound. Offer is present only
// after the customer has selected a credit kind. It never includes the full
// phone, internal identifiers, customer ids, or customer_reference.
type GetExternalOutput struct {
	// Token is the public checkout identifier.
	Token model.CheckoutSessionToken

	// Status is the effective status. Open sessions past expires_at are
	// projected as expired without a write.
	Status model.CheckoutSessionStatus

	// MerchantDisplayName is the merchant's public trade name.
	MerchantDisplayName string

	// AmountMinor is the requested checkout amount in minor units.
	AmountMinor uint64

	// Currency is the checkout currency.
	Currency model.Currency

	// EvaluationGeneration is the offer version Confirm / OTP must echo.
	EvaluationGeneration int

	// PreferredCreditKind is the advisory merchant preference when set.
	PreferredCreditKind model.CreditKind

	// DefaultCreditKind is PreferredCreditKind when that option is currently
	// available; otherwise empty.
	DefaultCreditKind model.CreditKind

	// SelectedCreditKind is the customer-selected product when set.
	SelectedCreditKind model.CreditKind

	// CreditOptions lists customer financing choices with amounts when bound.
	CreditOptions []CreditOption

	// Offer is the persisted financing projection when a Decision is linked
	// after customer selection. Nil before selection.
	Offer *Offer

	// Verification describes the phone possession proof step (mask only).
	Verification ExternalVerification

	// ExpiresAt is when the open handoff stops being usable.
	ExpiresAt time.Time
}
