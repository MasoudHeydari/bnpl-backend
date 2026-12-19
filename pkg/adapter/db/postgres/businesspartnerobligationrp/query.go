package businesspartnerobligationrp

import (
	"context"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// linkFrom joins a partner's memberships to the contracts created by the same
// credit owner inside the membership window [created_at, terminated_at).
//
// The window is the immutable fact the link is built on. It never reads the
// current membership status or the current guarantee agreement status as a
// filter, so terminating a membership or letting a guarantee expire never
// removes an obligation. Windows of one owner never overlap, so a contract
// matches at most one membership of a partner.
//
// The guarantee agreement is evidence only: the partner's latest guarantee
// whose validity started on or before the contract was created.
const linkFrom = `
FROM business_partner_memberships m
JOIN contracts c
  ON c.credit_owner_id = m.credit_owner_id
 AND c.created_at >= m.created_at
 AND (m.terminated_at IS NULL OR c.created_at < m.terminated_at)
LEFT JOIN LATERAL (
	SELECT a.id
	FROM agreements a
	WHERE a.business_partner_id = m.business_partner_id
	  AND a.agreement_type = 'organizational_credit_guarantee'
	  AND a.status IN ('active', 'suspended', 'expired', 'terminated')
	  AND COALESCE(a.valid_from, a.created_at) <= c.created_at
	ORDER BY COALESCE(a.valid_from, a.created_at) DESC, a.created_at DESC, a.id DESC
	LIMIT 1
) g ON TRUE
`

const linkColumns = `
	m.business_partner_id AS business_partner_id,
	c.id AS contract_id,
	c.credit_owner_id AS credit_owner_id,
	m.id AS membership_id,
	m.status AS membership_status,
	m.created_at AS membership_created_at,
	m.terminated_at AS membership_terminated_at,
	g.id AS guarantee_agreement_id,
	c.status AS contract_status,
	c.currency AS currency,
	c.requested_amount_minor AS requested_amount_minor,
	c.remaining_principal_amount_minor AS remaining_principal_amount_minor,
	c.created_at AS contract_created_at
`

// obligationStatuses are the contract statuses that carry an obligation.
// payment_pending, canceled and expired contracts never financed anything.
var obligationStatuses = []model.ContractStatus{
	model.ActiveContractStatus,
	model.CancelingContractStatus,
	model.DefaultedContractStatus,
	model.CompletedContractStatus,
}

// GetContractLink returns the link between a partner and a contract. A
// contract that is not tied to the partner is reported as resource-not-found.
func GetContractLink[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	businessPartnerID model.BusinessPartnerID,
	contractID model.ContractID,
) (model.BusinessPartnerContractLink, error) {
	const op = "businesspartnerobligationrp.GetContractLink"

	if businessPartnerID.IsZero() || contractID.IsZero() {
		return model.BusinessPartnerContractLink{}, cerr.InvalidArgument(
			fmt.Errorf("%s: %w: identities are required", op, model.ErrInvalidBusinessPartnerContractLink),
		)
	}

	const query = `SELECT` + linkColumns + linkFrom + `
WHERE m.business_partner_id = $1
  AND c.id = $2
  AND c.status = ANY($3::text[])
ORDER BY m.created_at DESC, m.id DESC
LIMIT 1`

	link, err := postgres.QueryOne[model.BusinessPartnerContractLink](
		ctx,
		q,
		"get business partner contract link",
		query,
		businessPartnerID,
		contractID,
		statusStrings(),
	)
	if err != nil {
		return model.BusinessPartnerContractLink{}, fmt.Errorf("%s: %w", op, err)
	}

	return link, nil
}

// ListContractLinks returns obligation-carrying contracts tied to a partner
// using keyset pagination ordered by contract created_at DESC, id DESC.
func ListContractLinks[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	businessPartnerID model.BusinessPartnerID,
	page pagination.KeysetRequest,
) ([]model.BusinessPartnerContractLink, error) {
	const op = "businesspartnerobligationrp.ListContractLinks"

	if businessPartnerID.IsZero() {
		return nil, cerr.InvalidArgument(
			fmt.Errorf("%s: %w: business partner id is required", op, model.ErrInvalidBusinessPartnerContractLink),
		)
	}

	page.Order = pagination.OrderDesc
	page.Normalize()

	err := page.Validate()
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	args := []any{businessPartnerID, statusStrings()}
	conditions := []string{
		"m.business_partner_id = $1",
		"c.status = ANY($2::text[])",
	}

	keysetWhere, keysetArgs, err := postgres.KeysetWhere("c.created_at", "c.id", page, len(args)+1)
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	if keysetWhere != "" {
		conditions = append(conditions, keysetWhere)
		args = append(args, keysetArgs...)
	}

	limitSQL, limitArgs := postgres.Limit(page.Limit, len(args)+1)
	args = append(args, limitArgs...)

	query := `SELECT` + linkColumns + linkFrom + `
WHERE ` + strings.Join(conditions, `
  AND `) + `
ORDER BY c.created_at DESC, c.id DESC
` + limitSQL

	links, err := postgres.QueryAll[model.BusinessPartnerContractLink](
		ctx,
		q,
		"list business partner contract links",
		query,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return links, nil
}

func statusStrings() []string {
	out := make([]string, 0, len(obligationStatuses))
	for _, status := range obligationStatuses {
		out = append(out, string(status))
	}

	return out
}
