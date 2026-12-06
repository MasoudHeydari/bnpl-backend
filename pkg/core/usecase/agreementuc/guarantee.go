package agreementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

// ErrGuaranteeCapacityExceeded reports that a business partner's guarantee is
// over-committed or cannot cover an additional amount.
var ErrGuaranteeCapacityExceeded = errors.New("guarantee capacity exceeded")

var _ businesspartneruc.GuaranteeValidator = (*GuaranteeValidator)(nil)

// GuaranteeValidator is the Agreement-backed businesspartneruc.GuaranteeValidator.
//
// A business partner has an active guarantee when an organizational credit
// guarantee agreement is effective now (active, inside its validity window)
// and carries every required signer acceptance of its document. Capacity is
// the guarantee ceiling minus the credit the partner's organizational members
// can still draw (model.ComputeGuaranteeCapacity). When several guarantees
// are effective, the one with the least remaining capacity decides.
//
// Every failure, including a lookup error, denies the guarantee (fail
// closed). The checks are read-only and not a reservation: callers that
// commit credit must run AssertCapacity while holding the credit owner lock
// so concurrent commitments serialize.
type GuaranteeValidator struct {
	pool       repo.Pool
	agreements repo.Agreement
	accounts   repo.GuaranteeCreditAccount
	clock      clock.Clock
}

// NewGuaranteeValidator constructs the Agreement-backed guarantee validator.
func NewGuaranteeValidator(
	pool repo.Pool,
	agreements repo.Agreement,
	accounts repo.GuaranteeCreditAccount,
	clk clock.Clock,
) (*GuaranteeValidator, error) {
	const op = "agreementuc.NewGuaranteeValidator"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if agreements == nil {
		return nil, fmt.Errorf("%s: agreement repository is required", op)
	}

	if accounts == nil {
		return nil, fmt.Errorf("%s: guarantee credit account repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &GuaranteeValidator{
		pool:       pool,
		agreements: agreements,
		accounts:   accounts,
		clock:      clk,
	}, nil
}

// EnsureActiveGuarantee returns nil only when the partner has an effective,
// fully accepted guarantee that is not over-committed (capacity for a zero
// additional amount).
func (v *GuaranteeValidator) EnsureActiveGuarantee(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
) error {
	const op = "agreementuc.GuaranteeValidator.EnsureActiveGuarantee"

	_, err := v.AssertCapacity(ctx, businessPartnerID, 0)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// AssertCapacity returns the guarantee capacity and nil only when the partner
// has an effective guarantee, is not over-committed, and can cover
// additionalMinor more minor units.
func (v *GuaranteeValidator) AssertCapacity(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	additionalMinor uint64,
) (model.GuaranteeCapacity, error) {
	const op = "agreementuc.GuaranteeValidator.AssertCapacity"

	capacity, err := v.Capacity(ctx, businessPartnerID)
	if err != nil {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: %w", op, err)
	}

	if capacity.IsOverCommitted() {
		return capacity, fmt.Errorf(
			"%s: %w: committed %d exceeds guaranteed %d",
			op,
			ErrGuaranteeCapacityExceeded,
			capacity.Used,
			capacity.GuaranteedLimit,
		)
	}

	if !capacity.CanCommit(additionalMinor) {
		return capacity, fmt.Errorf(
			"%s: %w: requested %d exceeds remaining %d",
			op,
			ErrGuaranteeCapacityExceeded,
			additionalMinor,
			capacity.Remaining,
		)
	}

	return capacity, nil
}

// Capacity returns the current guarantee capacity of the partner. It returns
// businesspartneruc.ErrGuaranteeRequired when no effective, fully accepted
// guarantee exists.
func (v *GuaranteeValidator) Capacity(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
) (model.GuaranteeCapacity, error) {
	const op = "agreementuc.GuaranteeValidator.Capacity"

	if businessPartnerID.IsZero() {
		return model.GuaranteeCapacity{}, fmt.Errorf(
			"%s: %w: business partner id is required",
			op,
			businesspartneruc.ErrGuaranteeRequired,
		)
	}

	var (
		capacity model.GuaranteeCapacity
		found    bool
	)

	err := v.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := v.agreements.Conn(conn)
		accountQ := v.accounts.Conn(conn)

		now := v.clock.Now()

		candidates, err := agreementQ.ListEffectiveForBusinessPartner(
			ctx,
			businessPartnerID,
			model.OrganizationalCreditGuaranteeAgreementType,
			now,
		)
		if err != nil {
			return fmt.Errorf("%s: list effective guarantees: %w", op, err)
		}

		for _, agreement := range candidates {
			if !agreement.IsEffectiveAt(now) {
				continue
			}

			acceptances, err := agreementQ.ListAcceptances(ctx, agreement.ID)
			if err != nil {
				return fmt.Errorf("%s: list acceptances: %w", op, err)
			}

			if !agreement.HasRequiredAcceptances(acceptances) {
				continue
			}

			accounts, err := accountQ.ListOrganizationalByBusinessPartner(
				ctx,
				businessPartnerID,
				agreement.GuaranteedLimitCurrency,
			)
			if err != nil {
				return fmt.Errorf("%s: list member credit accounts: %w", op, err)
			}

			computed, err := agreement.GuaranteeCapacity(accounts, now)
			if err != nil {
				return fmt.Errorf("%s: compute capacity: %w", op, err)
			}

			if !found || computed.Remaining < capacity.Remaining {
				capacity = computed
				found = true
			}
		}

		return nil
	})
	if err != nil {
		return model.GuaranteeCapacity{}, err
	}

	if !found {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: %w", op, businesspartneruc.ErrGuaranteeRequired)
	}

	return capacity, nil
}
