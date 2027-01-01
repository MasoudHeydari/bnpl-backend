package customercredituc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetSummary returns the authenticated customer's current BNPL credit summary.
//
// CreditAccount is the single current-state source for both governed credit
// capacity and committed financed exposure. The immutable credit_transactions
// journal explains how that state changed; it is not recomputed as a financial
// ledger.
func (uc *UseCase) GetSummary(ctx context.Context, input Input) (Output, error) {
	kind := model.EffectiveCreditKind(input.CreditKind)
	if !kind.IsValid() {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("unsupported credit_kind %q", input.CreditKind))
	}

	summaries, err := uc.readSummaries(ctx, input, []model.CreditKind{kind})
	if err != nil {
		return Output{}, err
	}

	return summaries.Credits[0], nil
}

// readSummaries resolves identity outside the database. If the authenticated
// profile must be established, that happens before reading every credit kind
// from one repeatable, read-only snapshot on the same connection.
func (uc *UseCase) readSummaries(ctx context.Context, input Input, kinds []model.CreditKind) (AllSummariesOutput, error) {
	identity, err := uc.resolveActiveExternalCustomerIdentity(ctx, input.SubjectID.AsExternalSubjectID())
	if err != nil {
		return AllSummariesOutput{}, err
	}

	now := uc.clock.Now().UTC()
	output := AllSummariesOutput{Credits: make([]Output, 0, len(kinds))}
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var profile model.CustomerProfile
		if err := conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			customerProfileQ := uc.customerProfile.Tx(tx)
			profile, err = uc.ensureActiveCustomerProfile(
				ctx,
				customerProfileQ,
				input.SubjectID.AsExternalSubjectID(),
				identity.ExternalCustomerID,
				identity.NationalCode,
				now,
			)
			return err
		}); err != nil {
			return err
		}

		if !profile.IsActive() {
			return cerr.Conflict(fmt.Errorf("customer profile is not active"))
		}

		// Product currency is defined by jurisdiction, not by whether a managed
		// origination policy happens to be active today. The current IR products
		// use IRR; account currency is taken from the returned account itself.
		if profile.Jurisdiction != model.IRJurisdiction {
			return cerr.ServiceUnavailable(fmt.Errorf("credit product currency is not configured for this jurisdiction"))
		}

		currency := model.IRRCurrency
		output.CustomerID = profile.ID
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			customerProfileQ := uc.customerProfile.Tx(tx)
			current, err := customerProfileQ.GetByExternalSubjectID(ctx, input.SubjectID.AsExternalSubjectID())
			if err != nil {
				return err
			}

			if current.ID != profile.ID || current.ExternalCustomerID != identity.ExternalCustomerID {
				return cerr.Conflict(fmt.Errorf("customer profile identity changed"))
			}

			if !current.IsActive() {
				return cerr.Conflict(fmt.Errorf("customer profile is not active"))
			}

			profile = current
			accountQ := uc.creditAccount.Tx(tx)
			var assessed bool
			var blocked bool
			var restriction string
			var scope purchasegate.Assessment
			guaranteeByCurrency := make(map[model.Currency]bool)
			for _, kind := range kinds {
				item := zeroSummary(profile.ID, currency)
				item.CreditKind = kind
				request, err := uc.latestCreditRequest(ctx, tx, profile.ID, kind)
				if err != nil {
					return err
				}

				item.CreditRequest = request
				account, err := accountQ.GetByCustomerIDCurrencyAndKind(ctx, profile.ID, currency, kind)
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					output.Credits = append(output.Credits, item)
					continue
				}

				if err != nil {
					return err
				}

				if account.Currency != currency {
					return cerr.InternalError(fmt.Errorf("credit account currency does not match product jurisdiction"))
				}

				if account.Status.IsActive() && !account.IsUsableAt(now) {
					// Observing an expiration does not mutate account state.
					account.Status = model.ExpiredCreditAccountStatus
				}

				if !assessed {
					customerRestrictionQ := uc.customerRestriction.Tx(tx)
					installmentQ := uc.installment.Tx(tx)
					defaultEpisodeQ := uc.defaultEpisode.Tx(tx)
					blocked, restriction, err = newCreditUsageBlocked(
						ctx,
						customerRestrictionQ,
						installmentQ,
						defaultEpisodeQ,
						profile.ID,
						now,
						uc.collectionsPolicy,
					)
					if err != nil {
						return err
					}

					scope, err = uc.purchaseGate.Assess(ctx, tx, profile.CreditOwnerID)
					if err != nil {
						return err
					}

					assessed = true
				}

				monthlyBlocked := false
				if kind == model.PayNextMonthCreditKind {
					monthlyBlocked, err = monthlyPreviousCycleBlocked(
						ctx,
						accountQ,
						profile.ID,
						account.Currency,
						now,
					)
					if err != nil {
						return err
					}
				}

				item = summaryFromAccount(account, blocked || monthlyBlocked)
				item.CustomerID, item.CreditKind, item.CreditRequest = profile.ID, kind, request
				switch {
				case blocked:
					item.CreditUsage.Reason = restriction

				case monthlyBlocked:
					item.CreditUsage.Reason = "previous_month_unpaid"
				}

				allowed := scope
				if scope.Allowed && item.PurchaseAllowed && kind.IsEnabled() {
					valid, checked := guaranteeByCurrency[account.Currency]
					if !checked {
						switch err := uc.orgGuarantee.ReadForOwner(
							ctx,
							tx,
							profile.CreditOwnerID,
							account.Currency,
							now,
						); {
						case err == nil:
							valid = true

						case errors.Is(err, purchasegate.ErrGuaranteeRequired) ||
							errors.Is(err, purchasegate.ErrGuaranteeCapacityExceeded) ||
							errors.Is(err, purchasegate.ErrGuaranteeMembershipRestricted):
							valid = false

						default:
							// Service/DB errors are not an absent balance or a
							// business suspension. Report the operational failure.
							return err
						}

						guaranteeByCurrency[account.Currency] = valid
					}

					allowed.Allowed = valid
				} else if !kind.IsEnabled() {
					allowed.Allowed = false
				}

				output.Credits = append(output.Credits, applyScopeGate(item, allowed))
			}

			return nil
		})
	})
	if err != nil {
		return AllSummariesOutput{}, err
	}

	for _, item := range output.Credits {
		uc.observer.AvailabilityRetrieved(ctx, item.CustomerID, string(item.Status))
		if item.CreditUsage.Status == "restricted" {
			uc.observer.UsageRestricted(ctx, item.CustomerID, item.CreditUsage.Reason)
		}
	}
	return output, nil
}

func summaryFromAccount(account model.CreditAccount, newCreditBlocked bool) Output {
	status := SummaryStatusActive
	remaining := account.AvailableAmountMinor()
	outstanding := account.ExposureAmountMinor
	if !account.Status.IsActive() {
		status = SummaryStatusExpired
		remaining = 0
	}

	// Stored capacity/exposure remain authoritative on CreditAccount. Remaining
	// stays visible while purchases are blocked; spendable capacity is zeroed.
	spendable := remaining
	available := remaining
	if newCreditBlocked {
		spendable = 0
		available = 0
	}

	usage := CreditUsage{Status: "allowed"}
	if newCreditBlocked {
		// Reason is overwritten by the caller with the public restriction reason
		// (collections_due, collections_default, credit_usage_restricted, …).
		usage = CreditUsage{Status: "restricted"}
	}

	if status != SummaryStatusActive && !newCreditBlocked {
		usage = CreditUsage{Status: "unavailable"}
	}

	return Output{
		CreditUsage:            usage,
		CustomerID:             account.CustomerID,
		LimitAmountMinor:       account.LimitAmountMinor,
		OutstandingAmountMinor: outstanding,
		RemainingAmountMinor:   remaining,
		AvailableAmountMinor:   available,
		PurchaseAllowed:        status == SummaryStatusActive && !newCreditBlocked,
		SpendableAmountMinor:   spendable,
		Currency:               account.Currency,
		Status:                 status,
		LimitStatus:            &account.Status,
		ExpiresAt:              account.ExpiresAt,
	}
}

// applyScopeGate limits only new spending. Historical account exclusion
// belongs to the repository's current-generation selection, not an inference
// from the owner merely having an explicit personal scope.
func applyScopeGate(output Output, assessment purchasegate.Assessment) Output {
	if assessment.Allowed {
		return output
	}

	// Limit, outstanding, and remaining stay visible so the frontend can render
	// inactive organizational credit. Only spendable capacity is cleared.
	output.AvailableAmountMinor = 0
	output.SpendableAmountMinor = 0
	output.PurchaseAllowed = false

	if output.Status == SummaryStatusActive {
		output.CreditUsage = CreditUsage{
			Status: "restricted",
			Reason: purchasegate.PublicReason,
		}
	}

	return output
}

func zeroSummary(customerID model.CustomerID, currency model.Currency) Output {
	return Output{
		CreditUsage:            CreditUsage{Status: "unavailable"},
		CustomerID:             customerID,
		LimitAmountMinor:       0,
		OutstandingAmountMinor: 0,
		RemainingAmountMinor:   0,
		AvailableAmountMinor:   0,
		SpendableAmountMinor:   0,
		PurchaseAllowed:        false,
		Currency:               currency,
		Status:                 SummaryStatusNotAssigned,
		LimitStatus:            nil,
		ExpiresAt:              nil,
	}
}

// ensureActiveCustomerProfile creates an active IR customer profile when missing.
// Existing profiles are never overwritten or reactivated.
func (uc *UseCase) ensureActiveCustomerProfile(
	ctx context.Context,
	profileQ repo.CustomerProfileTxQueryer,
	externalSubjectID model.ExternalSubjectID,
	externalCustomerID model.ExternalCustomerID,
	nationalCode string,
	now time.Time,
) (model.CustomerProfile, error) {
	profile, _, err := profileQ.EnsureExists(
		ctx,
		externalSubjectID,
		externalCustomerID,
		model.IRJurisdiction,
		model.ActiveCustomerStatus,
		now,
		now,
		nationalCode,
	)
	if err != nil {
		return model.CustomerProfile{}, err
	}

	return profile, nil
}

type Output struct {
	CreditRequest *model.CreditRequestSummary

	CreditUsage CreditUsage

	// CustomerID is the internal customer_profiles.id primary key.
	CustomerID model.CustomerID

	// CreditKind prevents the UI from combining unrelated credit capacities.
	CreditKind model.CreditKind

	// LimitAmountMinor is the governed total credit capacity in minor units.
	LimitAmountMinor uint64

	// OutstandingAmountMinor is committed financed exposure in minor units.
	// It remains visible while purchases are blocked (for example suspension).
	OutstandingAmountMinor uint64

	// RemainingAmountMinor is limit minus outstanding. It remains visible while
	// purchases are blocked so frontends can show inactive capacity.
	RemainingAmountMinor uint64

	// AvailableAmountMinor is remaining usable credit in minor currency units
	// (limit minus committed financed exposure; zero while new-credit use is blocked).
	// Prefer RemainingAmountMinor + SpendableAmountMinor for new clients.
	AvailableAmountMinor uint64

	// PurchaseAllowed reports whether the customer may start a new purchase
	// with this credit now. It is false while collections restrictions, an
	// unpaid previous cycle, or the credit scope (suspended, pending, or
	// terminating organizational membership) block new credit use.
	PurchaseAllowed bool

	// SpendableAmountMinor is the amount the customer can spend right now. It
	// equals RemainingAmountMinor when PurchaseAllowed is true and is zero
	// whenever PurchaseAllowed is false.
	SpendableAmountMinor uint64

	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency

	// Status is the current lifecycle status.
	Status SummaryStatus

	// LimitStatus is the persisted credit-limit status when a limit exists.
	LimitStatus *model.CreditAccountStatus

	// ExpiresAt is when the offer, session, or limit expires.
	ExpiresAt *time.Time
}
