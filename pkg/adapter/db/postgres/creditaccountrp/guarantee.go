package creditaccountrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify GuaranteeRepo implements the core guarantee credit account contract.
var _ repo.GuaranteeCreditAccount = (*GuaranteeRepo)(nil)

// GuaranteeRepo is the PostgreSQL implementation of the guarantee credit
// account read port. It is stateless and safe for concurrent reuse.
type GuaranteeRepo struct{}

// NewGuaranteeRepo returns a stateless PostgreSQL guarantee credit account repository.
func NewGuaranteeRepo() *GuaranteeRepo {
	return &GuaranteeRepo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *GuaranteeRepo) Conn(c repo.Conn) repo.GuaranteeCreditAccountConnQueryer {
	return guaranteeConnQueryer{Conn: postgres.MustConn(c)}
}

type guaranteeConnQueryer struct {
	*postgres.Conn
}

// Verify guaranteeConnQueryer implements the core guarantee credit account connection queryer contract.
var _ repo.GuaranteeCreditAccountConnQueryer = (*guaranteeConnQueryer)(nil)

// ListOrganizationalByBusinessPartner returns the accounts that draw on the
// business partner's guarantee.
func (q guaranteeConnQueryer) ListOrganizationalByBusinessPartner(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	currency model.Currency,
) ([]model.CreditAccount, error) {
	return ListOrganizationalByBusinessPartner(ctx, q.Conn, businessPartnerID, currency)
}

// ListOrganizationalByBusinessPartner lists credit accounts of credit owners
// whose open membership belongs to the partner and whose credit scope is
// organizational.
func ListOrganizationalByBusinessPartner[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	businessPartnerID model.BusinessPartnerID,
	currency model.Currency,
) ([]model.CreditAccount, error) {
	const query = `SELECT` + creditAccountColumns + `
FROM credit_accounts
WHERE currency = $2
	AND credit_owner_id IN (
		SELECT o.id
		FROM credit_owners o
		JOIN business_partner_memberships m ON m.id = o.open_membership_id
		WHERE m.business_partner_id = $1
			AND o.credit_scope = 'organizational'
			AND m.status IN ('pending', 'active', 'suspended', 'pending_termination')
	)
ORDER BY created_at, id`

	return postgres.QueryAll[model.CreditAccount](
		ctx,
		q,
		"list organizational credit accounts by business partner",
		query,
		businessPartnerID,
		currency,
	)
}
