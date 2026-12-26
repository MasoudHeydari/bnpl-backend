package businesspartnermembershiprp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	// maxListLimit bounds ListByPartner to a reviewable page.
	maxListLimit = 1000

	// membershipColumns is the shared projection used by all queries.
	membershipColumns = `
	id,
	business_partner_id,
	credit_owner_id,
	eligibility_decision_id,
	status,
	created_at,
	updated_at,
	suspended_at,
	termination_requested_at,
	termination_prior_status,
	terminated_at,
	last_decision_id
`
)

// Insert stores a new membership and returns the persisted row.
//
// The unique partial index on open memberships reports a second open
// membership for the same credit owner as a conflict.
func Insert[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	businessPartnerID model.BusinessPartnerID,
	creditOwnerID model.CreditOwnerID,
	status model.BusinessPartnerMembershipStatus,
	eligibilityDecisionID model.DecisionID,
	lastDecisionID *model.DecisionID,
	createdAt time.Time,
	updatedAt time.Time,
) (model.BusinessPartnerMembership, error) {
	const op = "businesspartnermembershiprp.Insert"

	if businessPartnerID.IsZero() {
		return model.BusinessPartnerMembership{}, fmt.Errorf("%s: business partner id is required", op)
	}

	if creditOwnerID.IsZero() {
		return model.BusinessPartnerMembership{}, fmt.Errorf("%s: credit owner id is required", op)
	}

	if !status.IsValid() {
		return model.BusinessPartnerMembership{}, fmt.Errorf("%s: %w", op, model.ErrInvalidBusinessPartnerMembershipStatus)
	}

	// Terminal and lifecycle-timestamp states are reached only through
	// UpdateStatus; a membership is always inserted as pending or active.
	if status != model.PendingBusinessPartnerMembershipStatus &&
		status != model.ActiveBusinessPartnerMembershipStatus {
		return model.BusinessPartnerMembership{}, fmt.Errorf("%s: unsupported initial status %q", op, status)
	}

	err := postgres.RequiredTimes(
		map[string]time.Time{
			"created_at": createdAt,
			"updated_at": updatedAt,
		},
	)
	if err != nil {
		return model.BusinessPartnerMembership{}, err
	}

	const query = `
INSERT INTO business_partner_memberships (
	business_partner_id,
	credit_owner_id,
	eligibility_decision_id,
	status,
	last_decision_id,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING` + membershipColumns

	return postgres.QueryOne[model.BusinessPartnerMembership](
		ctx,
		q,
		"insert business partner membership",
		query,
		businessPartnerID,
		creditOwnerID,
		eligibilityDecisionID,
		status,
		postgres.Nullable(lastDecisionID),
		createdAt,
		updatedAt,
	)
}

// GetByID returns a membership by id without locking it.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	const query = `
SELECT` + membershipColumns + `
FROM business_partner_memberships
WHERE id = $1`

	return postgres.QueryOne[model.BusinessPartnerMembership](
		ctx,
		q,
		"get business partner membership by id",
		query,
		id,
	)
}

// LockByID returns a membership by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	const query = `
SELECT` + membershipColumns + `
FROM business_partner_memberships
WHERE id = $1
FOR UPDATE`

	return postgres.QueryOne[model.BusinessPartnerMembership](
		ctx,
		q,
		"lock business partner membership by id",
		query,
		id,
	)
}

// LockOpenByCreditOwner returns the credit owner's open membership and locks it.
// Absence is reported as a resource-not-found error.
func LockOpenByCreditOwner[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	creditOwnerID model.CreditOwnerID,
) (model.BusinessPartnerMembership, error) {
	const query = `
SELECT` + membershipColumns + `
FROM business_partner_memberships
WHERE credit_owner_id = $1
	AND status IN ('pending', 'active', 'suspended', 'pending_termination')
FOR UPDATE`

	return postgres.QueryOne[model.BusinessPartnerMembership](
		ctx,
		q,
		"lock open business partner membership by credit owner",
		query,
		creditOwnerID,
	)
}

// UpdateStatus moves a membership to status and stamps the matching lifecycle
// timestamp. A nil lastDecisionID keeps the stored decision.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.BusinessPartnerMembershipID,
	status model.BusinessPartnerMembershipStatus,
	lastDecisionID *model.DecisionID,
	at time.Time,
) (model.BusinessPartnerMembership, error) {
	const op = "businesspartnermembershiprp.UpdateStatus"

	if !status.IsValid() {
		return model.BusinessPartnerMembership{}, fmt.Errorf("%s: %w", op, model.ErrInvalidBusinessPartnerMembershipStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"at": at})
	if err != nil {
		return model.BusinessPartnerMembership{}, err
	}

	// A request captures the actual source status and clears both live request
	// fields when ending; Decision and receipt history remain immutable.
	const query = `
UPDATE business_partner_memberships
SET
	status = $2::text,
	suspended_at = CASE WHEN $2::text = 'suspended' AND status = 'active' THEN $3::timestamptz ELSE suspended_at END,
	termination_requested_at = CASE WHEN $2::text = 'pending_termination' THEN $3::timestamptz ELSE NULL END,
	termination_prior_status = CASE WHEN $2::text = 'pending_termination' THEN status ELSE NULL END,
	terminated_at = CASE WHEN $2::text = 'terminated' THEN $3::timestamptz ELSE NULL END,
	last_decision_id = COALESCE($4::uuid, last_decision_id),
	updated_at = $3::timestamptz
WHERE id = $1
RETURNING` + membershipColumns

	return postgres.QueryOne[model.BusinessPartnerMembership](
		ctx,
		q,
		"update business partner membership status",
		query,
		id,
		status,
		at,
		postgres.Nullable(lastDecisionID),
	)
}

// ListByPartner returns memberships of a business partner ordered by creation
// time then id. An empty result is not an error.
func ListByPartner[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	businessPartnerID model.BusinessPartnerID,
	limit uint,
) ([]model.BusinessPartnerMembership, error) {
	const op = "businesspartnermembershiprp.ListByPartner"

	if limit == 0 || limit > maxListLimit {
		return nil, fmt.Errorf("%s: limit must be between 1 and %d", op, maxListLimit)
	}

	const query = `
SELECT` + membershipColumns + `
FROM business_partner_memberships
WHERE business_partner_id = $1
ORDER BY created_at, id
LIMIT $2`

	memberships, err := postgres.QueryAll[model.BusinessPartnerMembership](
		ctx,
		q,
		"list business partner memberships by partner",
		query,
		businessPartnerID,
		int64(limit),
	)
	if err != nil {
		return nil, err
	}

	if memberships == nil {
		return []model.BusinessPartnerMembership{}, nil
	}

	return memberships, nil
}

// InsertEligibility binds an approved decision to its partner and owner.
func InsertEligibility[Q postgres.Queryer](ctx context.Context, q Q, decisionID model.DecisionID, partner model.BusinessPartnerID, owner model.CreditOwnerID) error {
	const query = `
INSERT INTO business_partner_membership_eligibilities (decision_id, business_partner_id, credit_owner_id)
VALUES ($1, $2, $3)
RETURNING decision_id`
	type inserted struct {
		DecisionID model.DecisionID `db:"decision_id"`
	}
	_, err := postgres.QueryOne[inserted](
		ctx,
		q,
		"insert partner membership eligibility",
		query,
		decisionID,
		partner,
		owner,
	)
	return err
}

// GetEligibility loads the approval and the membership that consumed it.
func GetEligibility[Q postgres.Queryer](ctx context.Context, q Q, decisionID model.DecisionID) (model.BusinessPartnerMembershipEligibility, error) {
	const query = `
SELECT e.decision_id, e.business_partner_id, e.credit_owner_id, m.id AS consumed_by
FROM business_partner_membership_eligibilities e
LEFT JOIN business_partner_memberships m ON m.eligibility_decision_id = e.decision_id
WHERE e.decision_id = $1`
	return postgres.QueryOne[model.BusinessPartnerMembershipEligibility](
		ctx,
		q,
		"get partner membership eligibility",
		query,
		decisionID,
	)
}
