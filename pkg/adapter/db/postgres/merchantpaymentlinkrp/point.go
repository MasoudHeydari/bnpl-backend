package merchantpaymentlinkrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantPointPaymentLinkTxQueryer = (*txQueryer)(nil)

const pointVersionColumns = "id, root_link_id, version, status, valid_until"

func (q txQueryer) CreatePointRoot(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	id model.MerchantPaymentLinkID,
	token string,
	now time.Time,
) (model.MerchantPointPaymentLink, error) {
	return q.insertPointVersion(
		ctx,
		scope,
		id,
		id,
		nil,
		1,
		token,
		now,
	)
}

func (q txQueryer) InsertPointSuccessor(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	previous model.MerchantPointPaymentLink,
	id model.MerchantPaymentLinkID,
	token string,
	now time.Time,
) (model.MerchantPointPaymentLink, error) {
	return q.insertPointVersion(
		ctx,
		scope,
		id,
		previous.RootLinkID,
		&previous.ID,
		previous.Version+1,
		token,
		now,
	)
}

func (q txQueryer) insertPointVersion(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	id model.MerchantPaymentLinkID,
	root model.MerchantPaymentLinkID,
	previous *model.MerchantPaymentLinkID,
	version int64,
	token string,
	now time.Time,
) (model.MerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.insertPointVersion"
	const statement = `
INSERT INTO merchant_payment_links (
	id, root_link_id, previous_link_id, version, merchant_profile_id, external_merchant_id,
	merchant_acceptance_point_id, public_token, status, valid_from, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'active', $9, $9, $9)
RETURNING ` + pointVersionColumns

	return postgres.QueryOne[model.MerchantPointPaymentLink](
		ctx,
		q.Tx,
		op,
		statement,
		id,
		root,
		previous,
		version,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		token,
		now.UTC(),
	)
}

func (q txQueryer) LockPointVersion(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	id model.MerchantPaymentLinkID,
) (model.MerchantPointPaymentLink, error) {
	const op = "merchantpaymentlinkrp.LockPointVersion"
	const statement = `SELECT ` + pointVersionColumns + `
FROM merchant_payment_links
WHERE merchant_profile_id = $1 AND external_merchant_id = $2
	AND merchant_acceptance_point_id = $3 AND id = $4
FOR UPDATE`

	return postgres.QueryOne[model.MerchantPointPaymentLink](
		ctx,
		q.Tx,
		op,
		statement,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		id,
	)
}

func (q txQueryer) RevokePointRoot(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
	now time.Time,
) ([]model.MerchantPaymentLinkID, error) {
	const op = "merchantpaymentlinkrp.RevokePointRoot"
	const statement = `
WITH changed AS (
	UPDATE merchant_payment_links
	SET status = 'revoked', updated_at = $5
	WHERE merchant_profile_id = $1 AND external_merchant_id = $2
		AND merchant_acceptance_point_id = $3 AND root_link_id = $4
		AND status IN ('active', 'retiring')
	RETURNING id, version
)
SELECT id FROM (
	SELECT id, version FROM changed
	UNION ALL
	SELECT id, version FROM merchant_payment_links
	WHERE merchant_profile_id = $1 AND external_merchant_id = $2
		AND merchant_acceptance_point_id = $3 AND root_link_id = $4 AND status = 'revoked'
) versions
ORDER BY version`

	type row struct {
		ID model.MerchantPaymentLinkID `db:"id"`
	}

	rows, err := postgres.QueryAll[row](
		ctx,
		q.Tx,
		op,
		statement,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		rootID,
		now.UTC(),
	)
	if err != nil {
		return nil, err
	}

	ids := make([]model.MerchantPaymentLinkID, 0, len(rows))
	for _, version := range rows {
		ids = append(ids, version.ID)
	}

	return ids, nil
}

func (q txQueryer) LockPointLiveVersions(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPointPaymentLink, error) {
	const statement = `SELECT ` + pointVersionColumns + `
FROM merchant_payment_links
WHERE merchant_profile_id = $1 AND external_merchant_id = $2
	AND merchant_acceptance_point_id = $3 AND root_link_id = $4
	AND status IN ('active', 'retiring')
ORDER BY version
FOR UPDATE`

	return postgres.QueryAll[model.MerchantPointPaymentLink](
		ctx,
		q.Tx,
		"lock active and retiring point link versions",
		statement,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		rootID,
	)
}

func (q txQueryer) TransitionPointVersion(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	id model.MerchantPaymentLinkID,
	from model.MerchantPaymentLinkStatus,
	to model.MerchantPaymentLinkStatus,
	deadline *time.Time,
	now time.Time,
) error {
	const statement = `UPDATE merchant_payment_links
SET status = $5, valid_until = CASE WHEN $5 = 'retiring' THEN $6::timestamptz ELSE valid_until END, updated_at = $7
WHERE merchant_profile_id = $1 AND external_merchant_id = $2 AND merchant_acceptance_point_id = $3
	AND id = $4 AND status = $8
RETURNING ` + pointVersionColumns

	_, err := postgres.QueryOne[model.MerchantPointPaymentLink](
		ctx,
		q.Tx,
		"transition exact point link version",
		statement,
		scope.MerchantProfileID,
		scope.ExternalMerchantID,
		scope.AcceptancePointID,
		id,
		to,
		deadline,
		now.UTC(),
		from,
	)

	return err
}
