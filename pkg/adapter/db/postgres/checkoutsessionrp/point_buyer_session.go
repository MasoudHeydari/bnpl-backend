package checkoutsessionrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type publishedPointBuyerSessionRow struct {
	pointOfferSourceRow
	ReturnURL               string                          `db:"return_url"`
	Status                  model.CheckoutSessionStatus     `db:"status"`
	CompletedAt             *time.Time                      `db:"completed_at"`
	CompletionMethod        *model.CheckoutCompletionMethod `db:"completion_method"`
	Token                   model.CheckoutSessionToken      `db:"public_token"`
	Origin                  model.CheckoutSessionOrigin     `db:"origin"`
	Channel                 model.PurchaseChannel           `db:"purchase_channel"`
	AmountMinor             uint64                          `db:"requested_amount_minor"`
	Currency                model.Currency                  `db:"currency"`
	SelectedKind            model.CreditKind                `db:"selected_kind"`
	ExpiresAt               time.Time                       `db:"expires_at"`
	DecisionID              *model.DecisionID               `db:"decision_id"`
	ContractID              *model.ContractID               `db:"contract_id"`
	ActivationRevision      int64                           `db:"activation_revision"`
	Description             string                          `db:"point_purchase_description"`
	SelectedPlanID          *model.FinancingPlanID          `db:"selected_point_plan_id"`
	SelectedPlanVersionID   *model.FinancingPlanVersionID   `db:"selected_point_plan_version_id"`
	ReceiptJSON             json.RawMessage                 `db:"receipt"`
	PlansJSON               json.RawMessage                 `db:"plans"`
	SelectedPlanUsable      bool                            `db:"selected_plan_usable"`
	PlanKind                model.CreditKind                `db:"plan_kind"`
	PlanCode                string                          `db:"plan_code"`
	PlanVersion             int                             `db:"plan_version"`
	PlanInstallments        int                             `db:"plan_installments"`
	PlanInitialPayment      bool                            `db:"plan_initial_payment"`
	SourceUsable            bool                            `db:"source_usable"`
	RetryPaymentAvailable   bool                            `db:"retry_payment_available"`
	FinancialClaim          bool                            `db:"financial_claim"`
	ContractStatus          model.ContractStatus            `db:"contract_status"`
	PaymentActionAttemptID  *model.PaymentAttemptID         `db:"payment_action_attempt_id"`
	CurrentPaymentAttemptID *model.PaymentAttemptID         `db:"current_payment_attempt_id"`
}

// ReadPublishedPointBuyerSession authorizes the buyer through the stored
// subject-to-profile mapping and matches the exact link token when present.
// Revocation and suspension affect current admission, never historical reads.
func (*Repo) ReadPublishedPointBuyerSession(
	ctx context.Context,
	conn repo.Conn,
	in repo.PublishedPointBuyerSessionQuery,
) (repo.PublishedPointBuyerSession, error) {
	const op = "checkoutsessionrp.ReadPublishedPointBuyerSession"

	if (in.SessionToken == "") == in.SessionID.IsZero() || in.Subject.IsZero() || in.At.IsZero() {
		return repo.PublishedPointBuyerSession{}, cerr.InvalidArgument(fmt.Errorf("%s: exact session and buyer scope are required", op))
	}

	statement := `
SELECT s.id, s.customer_id, s.evaluation_generation, s.merchant_profile_id,
       s.merchant_acceptance_point_id, s.merchant_payment_link_id, s.public_token,
       s.origin, s.purchase_channel, s.requested_amount_minor, s.currency, s.point_purchase_description, s.expires_at,
       s.status, s.completed_at, s.completion_method, s.return_url,
       s.decision_id, s.contract_id, l.point_activation_revision AS activation_revision,
       COALESCE(a.credit_kind, '') AS selected_kind, COALESCE(k.status, '') AS contract_status,
       s.selected_point_plan_id, s.selected_point_plan_version_id, candidates.plans,
       CASE WHEN s.status='completed' AND s.completion_method='automatic' AND k.activated_at IS NOT NULL
         AND k.financial_merchant_entitlement_id IS NOT NULL AND k.point_checkout_session_id=s.id THEN
         jsonb_build_object('receipt_id',k.id,'buyer_reference',k.customer_id,'merchant_display_name',m.display_name,
           'purchase_channel',k.purchase_channel,'plan_id',s.selected_point_plan_id,'plan_version_id',k.financing_plan_version_id,
           'plan_code',k.financing_plan_code,'credit_kind',k.credit_kind,'installment_count',k.installment_count,
           'requested_amount_minor',k.requested_amount_minor,'upfront_received_minor',` + postgres.PointUpfrontReceivedSQL("k") + `,
           'financed_amount_minor',k.approved_financed_amount_minor,'currency',k.currency,
           'purchased_at',k.activated_at,'completed_at',s.completed_at,'purchase_status',s.status,
           'contract_status',k.status,'description',s.point_purchase_description)
         ELSE 'null'::jsonb END AS receipt,
       candidates.selected_plan_usable,
       COALESCE(p.credit_kind,'') AS plan_kind, COALESCE(p.code,'') AS plan_code, COALESCE(v.version,0) AS plan_version,
       COALESCE(v.installment_count,0) AS plan_installments, COALESCE(v.initial_payment_required,false) AS plan_initial_payment,
       f.checkout_session_id IS NOT NULL AS financial_claim,
       CASE WHEN f.checkout_session_id IS NOT NULL AND s.status IN ('open','confirming','processing')
           AND k.status='payment_pending'
           AND LEAST(k.expires_at, COALESCE(k.financial_payment_expires_at,k.expires_at)) > $5
           AND k.financial_merchant_entitlement_id IS NULL AND k.financial_receivable_id IS NULL
           AND k.successful_financial_payment_attempt_id IS NULL
           AND NOT EXISTS (SELECT 1 FROM payment_attempts paid WHERE paid.contract_id=k.id
               AND (paid.state='succeeded' OR paid.financial_paid_at IS NOT NULL OR paid.applied_at IS NOT NULL))
           THEN (SELECT pa.id FROM payment_attempts pa WHERE pa.contract_id=k.id
               AND pa.purpose='checkout_first_installment' AND pa.state='submitted'
               AND pa.closed_by_sep_admission_command_id IS NULL
               AND NOT pa.financial_outcome_resolved
               AND pa.financial_payment_intent_id=k.financial_payment_intent_id
               AND pa.financial_payment_session_id=k.financial_payment_session_id
               AND pa.payment_url=k.financial_payment_link
               AND pa.financial_payment_expires_at=k.financial_payment_expires_at
               AND (pa.financial_payment_attempt_id IS NULL OR k.financial_payment_attempt_id IS NULL
                   OR pa.financial_payment_attempt_id=k.financial_payment_attempt_id)
               AND btrim(pa.payment_url) <> ''
               AND btrim(pa.financial_payment_intent_id) <> '' AND btrim(pa.financial_payment_session_id) <> '')
           END AS payment_action_attempt_id,
       (SELECT pa.id FROM payment_attempts pa WHERE pa.contract_id=k.id AND pa.purpose='checkout_first_installment'
           ORDER BY CASE WHEN EXISTS (SELECT 1 FROM payment_attempts newer WHERE newer.retry_of_attempt_id=pa.id) THEN 1 ELSE 0 END, pa.created_at DESC, pa.updated_at DESC, pa.id DESC LIMIT 1) AS current_payment_attempt_id,
       COALESCE(f.checkout_session_id IS NOT NULL AND s.status='open' AND k.status='payment_pending'
           AND LEAST(k.expires_at, COALESCE(k.financial_payment_expires_at,k.expires_at)) > $5
           AND k.financial_merchant_entitlement_id IS NULL AND k.financial_receivable_id IS NULL
           AND k.successful_financial_payment_attempt_id IS NULL
           AND EXISTS (SELECT 1 FROM payment_attempts pa WHERE pa.contract_id=k.id AND pa.purpose='checkout_first_installment'
               AND pa.state IN ('failed','canceled') AND pa.financial_outcome_resolved
               AND pa.financial_positive_observed_at IS NULL AND pa.financial_paid_at IS NULL AND pa.applied_at IS NULL)
           AND NOT EXISTS (SELECT 1 FROM payment_attempts pa WHERE pa.contract_id=k.id
               AND (pa.state NOT IN ('failed','canceled') OR NOT pa.financial_outcome_resolved
                   OR pa.financial_paid_at IS NOT NULL OR pa.applied_at IS NOT NULL)), false) AS retry_payment_available,
       COALESCE(e.to_status='active' AND e.revision=l.point_activation_revision
           AND candidates.has_available_plans
           AND m.status IN ('active', 'pending_review') AND m.commercial_status IN ('', 'ACTIVE')
           AND l.valid_from <= $5
           AND (l.status='active' OR (l.status='retiring' AND l.valid_until > $5)), false) AS source_usable
FROM checkout_sessions s
JOIN customer_profiles c ON c.id=s.customer_id
JOIN merchant_payment_links l ON l.id=s.merchant_payment_link_id
    AND l.merchant_profile_id=s.merchant_profile_id AND l.merchant_acceptance_point_id=s.merchant_acceptance_point_id
JOIN merchant_profiles m ON m.id=s.merchant_profile_id AND m.external_merchant_id=l.external_merchant_id
JOIN merchant_acceptance_point_lifecycle authorized ON authorized.acceptance_point_id=s.merchant_acceptance_point_id
    AND authorized.merchant_profile_id=s.merchant_profile_id AND authorized.revision=l.point_activation_revision
    AND authorized.to_status='active'
LEFT JOIN financing_plan_versions v ON v.id=s.selected_point_plan_version_id AND v.plan_id=s.selected_point_plan_id
LEFT JOIN financing_plans p ON p.id=v.plan_id
LEFT JOIN LATERAL (
    SELECT revision, to_status FROM merchant_acceptance_point_lifecycle
    WHERE acceptance_point_id=s.merchant_acceptance_point_id AND merchant_profile_id=s.merchant_profile_id
    ORDER BY revision DESC LIMIT 1
) e ON true
CROSS JOIN LATERAL (
    SELECT COALESCE(jsonb_agg(jsonb_build_object('plan_id',live.plan_id,'plan_version_id',live.plan_version_id,
        'credit_kind',fp.credit_kind,'name',fp.name,'code',fp.code,'version',fv.version,
        'installment_count',fv.installment_count,'initial_payment_required',fv.initial_payment_required)
        ORDER BY live.plan_id),'[]'::jsonb) AS plans,
        count(*) > 0 AS has_available_plans,
        COALESCE(bool_or(live.plan_version_id=s.selected_point_plan_version_id),false) AS selected_plan_usable
    FROM bnpl.point_live_plan_evidence(s.merchant_acceptance_point_id,e.revision,$5) live
    JOIN financing_plans fp ON fp.id=live.plan_id
    JOIN financing_plan_versions fv ON fv.id=live.plan_version_id AND fv.plan_id=fp.id
) candidates
LEFT JOIN checkout_decision_allocations a ON a.decision_id=s.decision_id AND a.customer_id=s.customer_id
    AND a.merchant_profile_id=s.merchant_profile_id AND a.purchase_source_id=l.id
    AND a.purchase_channel='payment_link' AND a.merchant_outlet_id IS NULL
LEFT JOIN point_checkout_financial_confirmations f ON f.checkout_session_id=s.id AND f.customer_id=s.customer_id
    AND f.buyer_subject_id=c.external_subject_id AND f.evaluation_generation=s.evaluation_generation
    AND f.merchant_profile_id=s.merchant_profile_id AND f.acceptance_point_id=s.merchant_acceptance_point_id
    AND f.payment_link_id=l.id AND f.activation_revision=l.point_activation_revision
    AND f.decision_id=s.decision_id AND f.contract_id=s.contract_id
LEFT JOIN contracts k ON k.id=s.contract_id AND k.point_checkout_session_id=s.id
    AND k.customer_id=s.customer_id AND k.merchant_profile_id=s.merchant_profile_id AND k.decision_id=s.decision_id
WHERE c.external_subject_id=$1
    AND (CASE WHEN $2 <> '' THEN s.public_token=$2 ELSE s.id=$3 END)
    AND ($4 = '' OR l.public_token=$4)
    AND s.origin='internal' AND s.purchase_channel='payment_link'
    AND s.merchant_outlet_id IS NULL AND s.merchant_acceptance_point_id IS NOT NULL
    AND s.idempotency_key LIKE 'point-publication-preparation:%'
    AND l.point_activation_revision > 0`

	row, err := postgres.QueryOne[publishedPointBuyerSessionRow](
		ctx,
		postgres.MustConn(conn),
		op,
		statement,
		in.Subject,
		in.SessionToken,
		in.SessionID,
		in.LinkToken,
		in.At.UTC(),
	)
	if err != nil {
		return repo.PublishedPointBuyerSession{}, err
	}

	hasSelection := row.SelectedPlanID != nil && row.SelectedPlanVersionID != nil
	if (row.SelectedPlanID == nil) != (row.SelectedPlanVersionID == nil) ||
		(row.DecisionID != nil) != hasSelection ||
		(hasSelection && (!row.PlanKind.IsValid() || row.SelectedKind != row.PlanKind)) ||
		(!hasSelection && (row.PlanKind != "" || row.SelectedKind != "" || row.ContractID != nil)) ||
		(row.ContractID != nil && row.ContractStatus == "") {
		return repo.PublishedPointBuyerSession{}, cerr.InternalError(fmt.Errorf("%s: invalid published decision or financial binding", op))
	}

	var receipt *model.PointPurchaseReceipt
	if err := json.Unmarshal(row.ReceiptJSON, &receipt); err != nil {
		return repo.PublishedPointBuyerSession{}, fmt.Errorf("%s: decode completed purchase receipt: %w", op, err)
	}
	var plans []repo.PointBuyerPlan
	if err := json.Unmarshal(row.PlansJSON, &plans); err != nil {
		return repo.PublishedPointBuyerSession{}, fmt.Errorf("%s: decode current plans: %w", op, err)
	}
	var selected model.PointActivationPlanSelection
	if row.SelectedPlanID != nil && row.SelectedPlanVersionID != nil {
		selected = model.PointActivationPlanSelection{PlanID: *row.SelectedPlanID, PlanVersionID: *row.SelectedPlanVersionID}
	}
	return repo.PublishedPointBuyerSession{
		Session: model.CheckoutSession{
			ID: row.SessionID, PublicToken: row.Token, Origin: row.Origin,
			MerchantProfileID: row.MerchantProfileID, PurchaseChannel: row.Channel,
			MerchantPaymentLinkID: &row.PaymentLinkVersionID, CustomerID: &row.CustomerID,
			RequestedAmountMinor: row.AmountMinor, PointPurchaseDescription: row.Description, Currency: row.Currency, SelectedCreditKind: row.SelectedKind,
			ExpiresAt: row.ExpiresAt, DecisionID: row.DecisionID, ContractID: row.ContractID,
			Status: row.Status, CompletedAt: row.CompletedAt, CompletionMethod: row.CompletionMethod, ReturnURL: row.ReturnURL,
			EvaluationGeneration: int(row.EvaluationGeneration),
		},
		Source: row.asPointCheckoutSource(), ActivationRevision: row.ActivationRevision,
		PlanKind: row.PlanKind, Plan: model.FinancingPlanPresentation{
			Code: row.PlanCode, Version: row.PlanVersion, InstallmentCount: row.PlanInstallments,
			InitialPaymentRequired: row.PlanInitialPayment,
		},
		Receipt: receipt, SelectedPlan: selected, Plans: plans, SelectedPlanUsable: row.SelectedPlanUsable,
		SourceUsable: row.SourceUsable, FinancialClaim: row.FinancialClaim, ContractStatus: row.ContractStatus, RetryPaymentAvailable: row.RetryPaymentAvailable,
		PaymentActionAttemptID: row.PaymentActionAttemptID, CurrentPaymentAttemptID: row.CurrentPaymentAttemptID,
	}, nil
}
