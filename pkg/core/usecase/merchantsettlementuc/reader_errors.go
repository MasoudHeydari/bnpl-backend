package merchantsettlementuc

import "github.com/parstis/bnpl-backend/pkg/core/cerr"

// merchantIDRequiredError reports a missing merchant identity. It is detected
// locally from the input, so there is no cause.
func merchantIDRequiredError() error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		"error.merchant_id_required",
		nil,
		cerr.Details{
			Fields: []string{"external_merchant_id"},
			Violations: []cerr.Violation{
				{
					Code:       "REQUIRED",
					MessageKey: "error.merchant_id_required",
					Fields:     []string{"external_merchant_id"},
				},
			},
		},
	)
}

// contractIDRequiredError reports a missing contract identifier.
func contractIDRequiredError() error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		"validation.contract_id_invalid",
		nil,
		cerr.Details{
			Fields: []string{"contract_id"},
			Violations: []cerr.Violation{
				{
					Code:       "REQUIRED",
					MessageKey: "validation.contract_id_invalid",
					Fields:     []string{"contract_id"},
				},
			},
		},
	)
}

// contractNotFoundError is the public not-found for a contract that does not
// exist or is not visible to the caller. The cause is kept for diagnostics only.
func contractNotFoundError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeContractNotFound,
		"error.contract_not_found",
		cause,
		cerr.Details{
			Fields: []string{},
			Violations: []cerr.Violation{
				{
					Code:       "NOT_FOUND",
					MessageKey: "error.contract_not_found",
					Fields:     []string{},
				},
			},
		},
	)
}

// commissionNotFoundError is the public not-found for a valid contract that has
// no assessed merchant commission.
func commissionNotFoundError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeResourceNotFound,
		"error.merchant_commission_not_found",
		cause,
		cerr.Details{
			Fields: []string{},
			Violations: []cerr.Violation{
				{
					Code:       "NOT_FOUND",
					MessageKey: "error.merchant_commission_not_found",
					Fields:     []string{},
				},
			},
		},
	)
}

// settlementPlanNotFoundError is the public not-found for a valid contract that
// has no merchant settlement plan.
func settlementPlanNotFoundError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeResourceNotFound,
		"error.merchant_settlement_plan_not_found",
		cause,
		cerr.Details{
			Fields: []string{},
			Violations: []cerr.Violation{
				{
					Code:       "NOT_FOUND",
					MessageKey: "error.merchant_settlement_plan_not_found",
					Fields:     []string{},
				},
			},
		},
	)
}
