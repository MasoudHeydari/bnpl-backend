package creditaccountrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.GuaranteeCreditAccount = (*GuaranteeRepo)(nil)

// GuaranteeRepo reads credit commitments attributable to an organizational sponsor.
type GuaranteeRepo struct{}

// NewGuaranteeRepo constructs the transaction-scoped commitment reader.
func NewGuaranteeRepo() *GuaranteeRepo { return &GuaranteeRepo{} }

// Conn binds the read-only commitment queryer to an existing connection.
func (r *GuaranteeRepo) Conn(c repo.Conn) repo.GuaranteeCreditAccountConnQueryer {
	return guaranteeReader[*postgres.Conn]{postgres.MustConn(c)}
}

// Tx binds the commitment reader to the existing transaction.
func (r *GuaranteeRepo) Tx(t repo.Tx) repo.GuaranteeCreditAccountTxQueryer {
	return guaranteeTx{guaranteeReader[*postgres.Tx]{postgres.MustTx(t)}}
}

type guaranteeReader[Q postgres.Queryer] struct{ q Q }
type guaranteeTx struct{ guaranteeReader[*postgres.Tx] }

func (r guaranteeTx) LockBusinessPartner(ctx context.Context, id model.BusinessPartnerID) (model.BusinessPartner, error) {
	return businesspartnerrp.LockByID(ctx, r.q, id)
}
func (r guaranteeTx) GetBusinessPartner(ctx context.Context, id model.BusinessPartnerID) (model.BusinessPartner, error) {
	return businesspartnerrp.GetByID(ctx, r.q, id)
}

func (r guaranteeReader[Q]) ListOrganizationalByBusinessPartner(ctx context.Context, partner model.BusinessPartnerID, currency model.Currency) ([]model.GuaranteeAccountCommitment, error) {
	// Historical membership attribution survives scope changes. A checkout
	// claim alone is not financial exposure. For a durable pending contract
	// count principal that remains after the initial payment (or all principal
	// for merchant funding). Pending->active and posting exposure are atomic;
	// a single SELECT observes one side or the other, never both.
	const query = `SELECT attributed.* FROM (
		SELECT ` + creditAccountColumns + `,
		EXISTS (SELECT 1 FROM credit_owners o
			WHERE o.id = a.credit_owner_id
				AND o.credit_scope = 'organizational'
				AND o.open_membership_id = a.membership_id
				AND o.scope_generation = a.scope_generation) AS current_attribution,
		COALESCE((SELECT GREATEST(0, c.approved_financed_amount_minor -
			CASE WHEN da.initial_payment_required THEN COALESCE(i.principal_amount_minor, 0) ELSE 0 END)
			FROM contracts c
			LEFT JOIN checkout_decision_allocations da ON da.decision_id = c.decision_id
			LEFT JOIN installments i ON i.contract_id = c.id AND i.installment_order = 1
			WHERE c.credit_owner_id = a.credit_owner_id
				AND c.credit_account_id = a.id AND c.status = 'payment_pending'), 0) AS pending_principal
		FROM credit_accounts a
		WHERE a.credit_scope = 'organizational'
			AND a.currency = $2
			AND a.membership_id IN (
				SELECT m.id FROM business_partner_memberships m WHERE m.business_partner_id = $1
			)
	) attributed`
	return postgres.QueryAll[model.GuaranteeAccountCommitment](
		ctx,
		r.q,
		"load guarantor account commitments",
		query,
		partner,
		currency,
	)
}
