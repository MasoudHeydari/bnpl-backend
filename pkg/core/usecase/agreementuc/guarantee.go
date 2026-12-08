package agreementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

// ErrGuaranteeCapacityExceeded reports that a business partner's guarantee is
// over-committed or cannot cover an additional amount.
var ErrGuaranteeCapacityExceeded = purchasegate.ErrGuaranteeCapacityExceeded

var _ businesspartneruc.GuaranteeValidator = (*GuaranteeValidator)(nil)

// GuaranteeValidator is the Agreement-backed businesspartneruc.GuaranteeValidator.
//
// A business partner has an active guarantee when an organizational credit
// guarantee agreement is effective now (active, inside its validity window)
// and carries every required signer acceptance of its document. Capacity is
// the guarantee ceiling minus the credit the partner's organizational members
// can still draw (model.ComputeGuaranteeCapacity). Exactly one accepted head
// may authorize new credit for a partner and currency.
//
// New commitments and partner lifecycle writes hold the same Partner row
// fence; no transaction path opens a nested connection.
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

// AssertCapacity is the advisory partner view. Allocation and checkout
// instead evaluate under the shared caller-owned transaction/fence.
func (v *GuaranteeValidator) AssertCapacity(ctx context.Context, id model.BusinessPartnerID, additionalMinor uint64) (model.GuaranteeCapacity, error) {
	cap, err := v.Capacity(ctx, id)
	if err != nil {
		return model.GuaranteeCapacity{}, err
	}

	if cap.IsOverCommitted() || !cap.CanCommit(additionalMinor) {
		return cap, ErrGuaranteeCapacityExceeded
	}

	return cap, nil
}

// Capacity supplies the configured product-currency administrative view.
func (v *GuaranteeValidator) Capacity(ctx context.Context, id model.BusinessPartnerID) (out model.GuaranteeCapacity, err error) {
	err = v.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			out, err = v.capacityTx(
				ctx,
				tx,
				id,
				model.IRRCurrency,
				v.clock.Now(),
				nil,
			)
			return err
		})
	})
	return out, err
}

// EnsureActiveGuaranteeTx validates the partner's guarantee in the same
// transaction. Membership lifecycle callers already hold the owner fence.
func (v *GuaranteeValidator) EnsureActiveGuaranteeTx(ctx context.Context, tx repo.Tx, id model.BusinessPartnerID, currency model.Currency) error {
	accountsQ := v.accounts.Tx(tx)
	if _, err := accountsQ.LockBusinessPartner(ctx, id); err != nil {
		return err
	}

	_, err := v.capacityTx(
		ctx,
		tx,
		id,
		currency,
		v.clock.Now(),
		nil,
	)
	return err
}

type limitChange struct {
	previousID model.CreditAccountID
	amount     uint64
}

func (v *GuaranteeValidator) capacityTx(
	ctx context.Context,
	tx repo.Tx,
	partner model.BusinessPartnerID,
	currency model.Currency,
	at time.Time,
	change *limitChange,
) (model.GuaranteeCapacity, error) {
	const op = "agreementuc.GuaranteeValidator.capacityTx"
	if partner.IsZero() {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: missing partner: %w", op, businesspartneruc.ErrGuaranteeRequired)
	}

	if !currency.IsValid() {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: invalid currency", op)
	}

	agreement, err := v.effectiveGuarantee(
		ctx,
		tx,
		partner,
		currency,
		at,
	)
	if err != nil {
		return model.GuaranteeCapacity{}, err
	}

	limit := agreement.GuaranteedLimitMinor

	accountsQ2 := v.accounts.Tx(tx)
	accounts, err := accountsQ2.ListOrganizationalByBusinessPartner(ctx, partner, currency)
	if err != nil {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: list member commitments: %w", op, err)
	}

	var projected *model.GuaranteeAccountCommitment
	if change != nil {
		var prior model.GuaranteeAccountCommitment
		if change.previousID.IsZero() {
			prior = model.GuaranteeAccountCommitment{CreditAccount: model.CreditAccount{Currency: currency}, CurrentAttribution: true}
		} else {
			for _, a := range accounts {
				if a.ID == change.previousID {
					prior = a
					break
				}
			}

			if prior.ID.IsZero() {
				return model.GuaranteeCapacity{}, fmt.Errorf("%s: previous account is not committed to this partner", op)
			}
		}

		adjusted, e := prior.WithLimit(change.amount)
		if e != nil {
			return model.GuaranteeCapacity{}, e
		}

		projected = &adjusted
	}

	capacity, err := model.ComputeProjectedGuaranteeCapacity(
		limit,
		currency,
		accounts,
		at,
		projected,
	)
	if err != nil {
		return model.GuaranteeCapacity{}, fmt.Errorf("%s: compute capacity: %w", op, err)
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

	return capacity, nil
}

// effectiveGuarantee resolves the only current legal instrument in this
// currency. Invalid or ambiguous state must never fall back to another row.
func (v *GuaranteeValidator) effectiveGuarantee(
	ctx context.Context,
	tx repo.Tx,
	partner model.BusinessPartnerID,
	currency model.Currency,
	at time.Time,
) (model.Agreement, error) {
	const op = "agreementuc.GuaranteeValidator.effectiveGuarantee"
	q := v.agreements.Tx(tx)
	candidates, err := q.ListEffectiveForBusinessPartner(ctx, partner, model.OrganizationalCreditGuaranteeAgreementType, at)
	if err != nil {
		return model.Agreement{}, fmt.Errorf("%s: list governing guarantees: %w", op, err)
	}

	var selected model.Agreement
	for _, a := range candidates {
		if a.GuaranteedLimitCurrency != currency || !a.IsEffectiveAt(at) {
			continue
		}

		if !selected.ID.IsZero() {
			return model.Agreement{}, fmt.Errorf("%s: ambiguous guarantee governance", op)
		}

		selected = a
	}

	if selected.ID.IsZero() {
		return model.Agreement{}, fmt.Errorf("%s: %w", op, businesspartneruc.ErrGuaranteeRequired)
	}

	acceptances, err := q.ListAcceptances(ctx, selected.ID)
	if err != nil {
		return model.Agreement{}, fmt.Errorf("%s: list acceptances: %w", op, err)
	}

	if !selected.HasRequiredAcceptances(acceptances) {
		return model.Agreement{}, fmt.Errorf("%s: %w", op, businesspartneruc.ErrGuaranteeRequired)
	}

	return selected, nil
}

// lockAgreementForWrite uses Partner → Agreement ordering for mutations that
// may add or remove a guarantee. Agreement party binding is immutable.
func (uc *UseCase) lockAgreementForWrite(ctx context.Context, tx repo.Tx, id model.AgreementID) (model.Agreement, error) {
	q := uc.agreements.Tx(tx)
	before, err := q.GetByID(ctx, id)
	if err != nil {
		return model.Agreement{}, err
	}

	if err := uc.fenceAgreementParty(ctx, tx, before); err != nil {
		return model.Agreement{}, err
	}

	return q.LockByID(ctx, id)
}
