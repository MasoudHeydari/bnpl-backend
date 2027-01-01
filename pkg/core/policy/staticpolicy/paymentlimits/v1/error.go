package v1

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func limitError(field string, maximum uint64) error {
	const op = "paymentlimitsv1.limitError"

	params := cerr.MessageParams{"field": field, "maximum": maximum}
	return cerr.NewPublicWithParams(
		cerr.CodeInvalidArgument,
		"error.payment_limit_exceeded",
		params,
		fmt.Errorf("%s: %s exceeds maximum %v", op, field, maximum),
		cerr.Details{
			Fields: []string{field},
			Violations: []cerr.Violation{{
				Code: "PAYMENT_LIMIT_EXCEEDED", MessageKey: "error.payment_limit_exceeded",
				MessageParams: params, Fields: []string{field},
			}},
		},
	)
}

func invalidCountError() error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		"validation.installment_id_invalid",
		fmt.Errorf("paymentlimitsv1.invalidCountError: at least one installment is required"),
		cerr.Details{Fields: []string{"installment_ids"}},
	)
}

// invalidAmountError differentiates zero cash from exceeding a monetary cap.
func invalidAmountError() error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		"error.requested_amount_must_be_greater_than_zero",
		model.ErrAmountMinorRequired,
		cerr.Details{Fields: []string{"amount_minor"}},
	)
}
