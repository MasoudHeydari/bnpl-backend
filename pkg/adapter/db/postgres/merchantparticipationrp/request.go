package merchantparticipationrp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	uniqueRequestCommandConstraint     = "uq_merchant_participation_requests_command"
	uniqueRequestIdempotencyConstraint = "uq_merchant_participation_requests_idempotency"
	emptyJSONObject                    = `{}`
)

// requestColumns is the shared request projection used by all queries.
const requestColumns = `
	id,
	external_merchant_id,
	merchant_profile_id,
	status,
	submitted_by,
	actor_kind,
	command_id,
	idempotency_key,
	idempotency_fingerprint,
	merchant_reference_snapshot,
	requested_financing_plan_codes,
	requested_purchase_channels,
	requested_external_outlet_ids,
	applicant_notes,
	review_notes,
	last_decision_id,
	reviewed_at,
	reviewed_by,
	created_at,
	updated_at
`

// requestRow mirrors the table columns; Payload fields are split out of the
// domain model because they are stored as jsonb columns.
type requestRow struct {
	ID                          model.MerchantParticipationRequestID     `db:"id"`
	ExternalMerchantID          model.ExternalMerchantID                 `db:"external_merchant_id"`
	MerchantProfileID           *model.MerchantProfileID                 `db:"merchant_profile_id"`
	Status                      model.MerchantParticipationRequestStatus `db:"status"`
	SubmittedBy                 model.SubjectID                          `db:"submitted_by"`
	ActorKind                   model.MerchantParticipationActorKind     `db:"actor_kind"`
	CommandID                   uuid.UUID                                `db:"command_id"`
	IdempotencyKey              string                                   `db:"idempotency_key"`
	IdempotencyFingerprint      string                                   `db:"idempotency_fingerprint"`
	MerchantReferenceSnapshot   json.RawMessage                          `db:"merchant_reference_snapshot"`
	RequestedFinancingPlanCodes []string                                 `db:"requested_financing_plan_codes"`
	RequestedPurchaseChannels   []model.PurchaseChannel                  `db:"requested_purchase_channels"`
	RequestedExternalOutletIDs  []model.ExternalOutletID                 `db:"requested_external_outlet_ids"`
	ApplicantNotes              string                                   `db:"applicant_notes"`
	ReviewNotes                 string                                   `db:"review_notes"`
	LastDecisionID              *model.DecisionID                        `db:"last_decision_id"`
	ReviewedAt                  *time.Time                               `db:"reviewed_at"`
	ReviewedBy                  *model.SubjectID                         `db:"reviewed_by"`
	CreatedAt                   time.Time                                `db:"created_at"`
	UpdatedAt                   time.Time                                `db:"updated_at"`
}

// toModel converts a table row into the domain request.
func (r requestRow) toModel() model.MerchantParticipationRequest {
	return model.MerchantParticipationRequest{
		ID:                        r.ID,
		ExternalMerchantID:        r.ExternalMerchantID,
		MerchantProfileID:         r.MerchantProfileID,
		Status:                    r.Status,
		SubmittedBy:               r.SubmittedBy,
		ActorKind:                 r.ActorKind,
		CommandID:                 r.CommandID,
		IdempotencyKey:            r.IdempotencyKey,
		IdempotencyFingerprint:    r.IdempotencyFingerprint,
		MerchantReferenceSnapshot: r.MerchantReferenceSnapshot,
		Payload: model.MerchantParticipationRequestPayload{
			RequestedFinancingPlanCodes: r.RequestedFinancingPlanCodes,
			RequestedPurchaseChannels:   r.RequestedPurchaseChannels,
			RequestedExternalOutletIDs:  r.RequestedExternalOutletIDs,
			ApplicantNotes:              r.ApplicantNotes,
		},
		ReviewNotes:    r.ReviewNotes,
		LastDecisionID: r.LastDecisionID,
		ReviewedAt:     r.ReviewedAt,
		ReviewedBy:     r.ReviewedBy,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

func queryRequest[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	operation string,
	query string,
	args ...any,
) (model.MerchantParticipationRequest, error) {
	row, err := postgres.QueryOne[requestRow](ctx, q, operation, query, args...)
	if err != nil {
		return model.MerchantParticipationRequest{}, err
	}

	return row.toModel(), nil
}

func queryRequests[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	operation string,
	query string,
	args ...any,
) ([]model.MerchantParticipationRequest, error) {
	rows, err := postgres.QueryAll[requestRow](ctx, q, operation, query, args...)
	if err != nil {
		return nil, err
	}

	requests := make([]model.MerchantParticipationRequest, 0, len(rows))
	for _, row := range rows {
		requests = append(requests, row.toModel())
	}

	return requests, nil
}

// marshalArray encodes a slice as a JSON array, never as JSON null.
func marshalArray[T any](values []T) (json.RawMessage, error) {
	if values == nil {
		values = []T{}
	}

	return json.Marshal(values)
}

// CreateRequest inserts a new submitted request and returns the persisted row.
// A duplicate command id or idempotency key is reported as a conflict.
func CreateRequest[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateMerchantParticipationRequestParams,
) (model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationrp.CreateRequest"

	if !params.ActorKind.IsValid() {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, model.ErrInvalidMerchantParticipationActorKind)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"created_at": params.CreatedAt})
	if err != nil {
		return model.MerchantParticipationRequest{}, err
	}

	plans, err := marshalArray(params.Payload.RequestedFinancingPlanCodes)
	if err != nil {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: encode financing plan codes: %w", op, err)
	}

	channels, err := marshalArray(params.Payload.RequestedPurchaseChannels)
	if err != nil {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: encode purchase channels: %w", op, err)
	}

	outlets, err := marshalArray(params.Payload.RequestedExternalOutletIDs)
	if err != nil {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: encode outlet ids: %w", op, err)
	}

	snapshot := params.MerchantReferenceSnapshot
	if len(snapshot) == 0 {
		snapshot = json.RawMessage(emptyJSONObject)
	}

	const query = `
INSERT INTO merchant_participation_requests (
	external_merchant_id,
	merchant_profile_id,
	status,
	submitted_by,
	actor_kind,
	command_id,
	idempotency_key,
	idempotency_fingerprint,
	merchant_reference_snapshot,
	requested_financing_plan_codes,
	requested_purchase_channels,
	requested_external_outlet_ids,
	applicant_notes,
	created_at,
	updated_at
)
VALUES ($1, $2, 'submitted', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $13)
RETURNING` + requestColumns

	request, err := queryRequest(
		ctx,
		q,
		"create merchant participation request",
		query,
		params.ExternalMerchantID,
		postgres.Nullable(params.MerchantProfileID),
		params.SubmittedBy,
		params.ActorKind,
		params.CommandID,
		params.IdempotencyKey,
		params.IdempotencyFingerprint,
		snapshot,
		plans,
		channels,
		outlets,
		params.Payload.ApplicantNotes,
		params.CreatedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniqueRequestCommandConstraint) ||
			postgres.IsUniqueViolation(err, uniqueRequestIdempotencyConstraint) {
			return model.MerchantParticipationRequest{}, cerr.Conflict(
				fmt.Errorf("%s: participation request command already exists", op),
			)
		}

		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	return request, nil
}

// GetRequestByID returns a request by id.
func GetRequestByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	const query = `SELECT` + requestColumns + `FROM merchant_participation_requests WHERE id = $1`

	return queryRequest(ctx, q, "get merchant participation request by id", query, id)
}

// LockRequestByID returns a request by id and locks it for update.
func LockRequestByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	const query = `SELECT` + requestColumns + `FROM merchant_participation_requests WHERE id = $1 FOR UPDATE`

	return queryRequest(ctx, q, "lock merchant participation request by id", query, id)
}

// GetRequestByIdempotencyKey returns the request created with the key.
func GetRequestByIdempotencyKey[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	idempotencyKey string,
) (model.MerchantParticipationRequest, error) {
	const query = `SELECT` + requestColumns + `FROM merchant_participation_requests WHERE idempotency_key = $1`

	return queryRequest(
		ctx,
		q,
		"get merchant participation request by idempotency key",
		query,
		idempotencyKey,
	)
}

// GetRequestByCommandID returns the request created by the command.
func GetRequestByCommandID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	commandID uuid.UUID,
) (model.MerchantParticipationRequest, error) {
	const query = `SELECT` + requestColumns + `FROM merchant_participation_requests WHERE command_id = $1`

	return queryRequest(ctx, q, "get merchant participation request by command id", query, commandID)
}

// FindOpenRequestByExternalMerchantID returns the merchant's open request.
func FindOpenRequestByExternalMerchantID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	externalMerchantID model.ExternalMerchantID,
) (model.MerchantParticipationRequest, error) {
	const query = `
SELECT` + requestColumns + `
FROM merchant_participation_requests
WHERE external_merchant_id = $1
	AND status IN ('submitted', 'under_review')
ORDER BY created_at DESC, id DESC
LIMIT 1`

	return queryRequest(
		ctx,
		q,
		"find open merchant participation request",
		query,
		externalMerchantID,
	)
}

// ListRequests returns requests matching the filter newest first using keyset
// pagination.
func ListRequests[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	filter repo.MerchantParticipationRequestListFilter,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	args := []any{string(filter.Status), postgres.Nullable(filter.ExternalMerchantID)}
	conditions := []string{
		"($1 = '' OR status = $1)",
		"($2::uuid IS NULL OR external_merchant_id = $2::uuid)",
	}

	return listRequestsPage(ctx, q, "list merchant participation requests", conditions, args, page)
}

// ListRequestsByExternalMerchantID returns a merchant's requests newest first
// using keyset pagination.
func ListRequestsByExternalMerchantID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	externalMerchantID model.ExternalMerchantID,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	args := []any{externalMerchantID}
	conditions := []string{"external_merchant_id = $1"}

	return listRequestsPage(
		ctx,
		q,
		"list merchant participation requests by external merchant id",
		conditions,
		args,
		page,
	)
}

func listRequestsPage[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	operation string,
	conditions []string,
	args []any,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	page.Order = pagination.OrderDesc
	page.Normalize()

	err := page.Validate()
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	keysetWhere, keysetArgs, err := postgres.KeysetWhere("created_at", "id", page, len(args)+1)
	if err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	if keysetWhere != "" {
		conditions = append(conditions, keysetWhere)
		args = append(args, keysetArgs...)
	}

	limitSQL, limitArgs := postgres.Limit(page.Limit, len(args)+1)
	args = append(args, limitArgs...)

	query := `SELECT` + requestColumns + `
FROM merchant_participation_requests
WHERE ` + strings.Join(conditions, `
	AND `) + `
ORDER BY created_at DESC, id DESC
` + limitSQL

	return queryRequests(ctx, q, operation, query, args...)
}

// UpdateRequestReview records a review outcome and returns the updated row.
func UpdateRequestReview[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.UpdateMerchantParticipationRequestReviewParams,
) (model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationrp.UpdateRequestReview"

	if !params.Status.IsValid() {
		return model.MerchantParticipationRequest{}, fmt.Errorf(
			"%s: %w",
			op,
			model.ErrInvalidMerchantParticipationRequestStatus,
		)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt})
	if err != nil {
		return model.MerchantParticipationRequest{}, err
	}

	const query = `
UPDATE merchant_participation_requests
SET
	status = $2,
	merchant_profile_id = COALESCE($3::uuid, merchant_profile_id),
	review_notes = $4,
	last_decision_id = COALESCE($5::uuid, last_decision_id),
	reviewed_by = $6,
	reviewed_at = $7,
	updated_at = $8
WHERE id = $1
RETURNING` + requestColumns

	request, err := queryRequest(
		ctx,
		q,
		"update merchant participation request review",
		query,
		params.ID,
		params.Status,
		postgres.Nullable(params.MerchantProfileID),
		params.ReviewNotes,
		postgres.Nullable(params.LastDecisionID),
		postgres.Nullable(params.ReviewedBy),
		params.ReviewedAt,
		params.UpdatedAt,
	)
	if err != nil {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: %w", op, err)
	}

	return request, nil
}
