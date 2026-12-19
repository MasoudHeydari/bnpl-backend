package customerfinancingfee

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
)

// Evaluation is the financing fee rate for one installment order.
type Evaluation struct {
	RateBPS          model.RateBPS  `json:"rate_bps"`
	Currency         model.Currency `json:"currency"`
	InstallmentOrder int            `json:"installment_order"`
	PolicyVersion    string         `json:"policy_version"`
}

// Evaluator computes financing fees for an installment and financed principal.
type Evaluator interface {
	Evaluate(installmentOrder int) (Evaluation, error)
	FeeForPrincipal(installmentOrder int, principalMinor uint64) (uint64, error)
}

// Policy is an immutable customer financing fee evaluator.
type Policy struct {
	configuration Configuration
	version       string
	ref           policy.Ref
}

// Configuration returns the bound commercial terms.
func (p Policy) Configuration() Configuration { return p.configuration }

// Ref returns the managed policy identity this evaluator is bound to.
func (p Policy) Ref() policy.Ref { return p.ref }

// FeeForPrincipal applies the rate for installmentOrder to principalMinor using
// half-up integer rounding (model.ApplyBPS).
//
// principalMinor must be the installment PRINCIPAL only. Upfront cash outside
// financing and merchant commission are never part of the fee base.
func (p Policy) FeeForPrincipal(installmentOrder int, principalMinor uint64) (uint64, error) {
	const op = "customerfinancingfee.Policy.FeeForPrincipal"

	evaluation, err := p.Evaluate(installmentOrder)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	fee, err := model.ApplyBPS(principalMinor, evaluation.RateBPS)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	return fee, nil
}

// Evaluate returns the rate for a 1-indexed installment_order.
//
// Order 1 uses first_installment_rate_bps. Orders >= 2 use
// subsequent_installment_rate_bps. Orders below 1 fail closed.
func (p Policy) Evaluate(installmentOrder int) (Evaluation, error) {
	const op = "customerfinancingfee.Policy.Evaluate"

	if installmentOrder < 1 {
		return Evaluation{}, fmt.Errorf("%s: installment_order %d must be >= 1", op, installmentOrder)
	}

	rate := p.configuration.FirstInstallmentRateBPS
	if installmentOrder >= 2 {
		rate = p.configuration.SubsequentInstallmentRateBPS
	}

	return Evaluation{
		RateBPS:          rate,
		Currency:         p.configuration.Currency,
		InstallmentOrder: installmentOrder,
		PolicyVersion:    p.version,
	}, nil
}
