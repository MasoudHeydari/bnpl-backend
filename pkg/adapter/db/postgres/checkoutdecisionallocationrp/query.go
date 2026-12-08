package checkoutdecisionallocationrp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const checkoutDecisionAllocationColumns = `
	decision_id,
	checkout_key,
	customer_id,
	merchant_profile_id,
	merchant_outlet_id,
	purchase_channel,
	purchase_source_id,
	merchant_order_id,
	requested_amount_minor,
	approved_financed_amount_minor,
	upfront_amount_minor,
	available_credit_minor,
	currency,
	installment_count,
	credit_kind,
	financing_plan_id,
	financing_plan_version_id,
	financing_plan_code,
	initial_payment_required,
	agreement_id,
	guarantee_agreement_id,
	agreement_template_id,
	agreement_template_version,
	business_rule_id,
	business_rule_version,
	expires_at,
	created_at
`

// Create inserts a checkout decision allocation and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	decisionID model.DecisionID,
	checkoutKey string,
	customerID model.CustomerID,
	merchantProfileID model.MerchantProfileID,
	merchantOutletID *model.MerchantOutletID,
	purchaseChannel model.PurchaseChannel,
	purchaseSourceID uuid.UUID,
	merchantOrderID *string,
	requestedAmountMinor uint64,
	approvedFinancedAmountMinor uint64,
	upfrontAmountMinor uint64,
	availableCreditMinor uint64,
	currency model.Currency,
	installmentCount int,
	planFreeze model.CheckoutFinancingPlanFreeze,
	agreementFreeze model.CheckoutAgreementFreeze,
	businessRuleID string,
	businessRuleVersion string,
	expiresAt time.Time,
	createdAt time.Time,
) (model.CheckoutDecisionAllocation, error) {
	const op = "checkoutdecisionallocationrp.Create"

	if err := postgres.RequiredTimes(map[string]time.Time{
		"expires_at": expiresAt,
		"created_at": createdAt,
	}); err != nil {
		return model.CheckoutDecisionAllocation{}, err
	}

	if !purchaseChannel.IsValid() {
		return model.CheckoutDecisionAllocation{}, cerr.InvalidArgument(
			fmt.Errorf("%s: unsupported purchase channel %q", op, purchaseChannel),
			map[string]any{"purchase_channel": purchaseChannel},
		)
	}

	if err := planFreeze.Validate(); err != nil {
		return model.CheckoutDecisionAllocation{}, cerr.InvalidArgument(
			fmt.Errorf("%s: financing plan freeze: %w", op, err),
			nil,
		)
	}

	if err := agreementFreeze.Validate(); err != nil {
		return model.CheckoutDecisionAllocation{}, cerr.InvalidArgument(
			fmt.Errorf("%s: agreement freeze: %w", op, err),
			nil,
		)
	}

	const query = `
INSERT INTO checkout_decision_allocations (
	decision_id,
	checkout_key,
	customer_id,
	merchant_profile_id,
	merchant_outlet_id,
	purchase_channel,
	purchase_source_id,
	merchant_order_id,
	requested_amount_minor,
	approved_financed_amount_minor,
	upfront_amount_minor,
	available_credit_minor,
	currency,
	installment_count,
	credit_kind,
	financing_plan_id,
	financing_plan_version_id,
	financing_plan_code,
	initial_payment_required,
	agreement_id,
	guarantee_agreement_id,
	agreement_template_id,
	agreement_template_version,
	business_rule_id,
	business_rule_version,
	expires_at,
	created_at
)
VALUES (
	$1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
	$11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
	$21, $22, $23, $24, $25, $26, $27
)
RETURNING` + checkoutDecisionAllocationColumns

	return postgres.QueryOne[model.CheckoutDecisionAllocation](
		ctx,
		q,
		"create checkout decision allocation",
		query,
		decisionID,
		checkoutKey,
		customerID,
		merchantProfileID,
		merchantOutletID,
		purchaseChannel,
		purchaseSourceID,
		merchantOrderID,
		requestedAmountMinor,
		approvedFinancedAmountMinor,
		upfrontAmountMinor,
		availableCreditMinor,
		currency,
		installmentCount,
		planFreeze.CreditKind,
		planFreeze.FinancingPlanID,
		planFreeze.FinancingPlanVersionID,
		planFreeze.FinancingPlanCode,
		planFreeze.InitialPaymentRequired,
		agreementFreeze.AgreementID,
		postgres.Nullable(agreementFreeze.GuaranteeAgreementID),
		agreementFreeze.AgreementTemplateID,
		agreementFreeze.AgreementTemplateVersion,
		businessRuleID,
		businessRuleVersion,
		expiresAt,
		createdAt,
	)
}

// GetByDecisionID returns a checkout decision allocation by decision id.
func GetByDecisionID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	decisionID model.DecisionID,
) (model.CheckoutDecisionAllocation, error) {
	const query = `SELECT` + checkoutDecisionAllocationColumns + `
FROM checkout_decision_allocations
WHERE decision_id = $1
`

	return postgres.QueryOne[model.CheckoutDecisionAllocation](
		ctx,
		q,
		"get checkout decision allocation by decision id",
		query,
		decisionID,
	)
}

// LockByDecisionID locks a checkout decision allocation by decision id.
func LockByDecisionID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	decisionID model.DecisionID,
) (model.CheckoutDecisionAllocation, error) {
	const query = `SELECT` + checkoutDecisionAllocationColumns + `
FROM checkout_decision_allocations
WHERE decision_id = $1
FOR UPDATE
`

	return postgres.QueryOne[model.CheckoutDecisionAllocation](
		ctx,
		q,
		"lock checkout decision allocation by decision id",
		query,
		decisionID,
	)
}
