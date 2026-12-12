package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type outletSnapshot struct {
	referenceFingerprint string
	OutletID             model.ExternalOutletID     `json:"outlet_id"`
	MerchantID           model.ExternalMerchantID   `json:"merchant_id"`
	Status               merchant.OperationalStatus `json:"status"`
	AggregateVersion     int64                      `json:"aggregate_version"`
	MerchantVersion      int64                      `json:"merchant_aggregate_version,omitempty"`
	Presences            []model.OutletPresence     `json:"presences"`
	OrderPreparationOnly bool                       `json:"order_preparation_only"`
}

type referenceSnapshot struct {
	merchantObservation  repo.MerchantReferenceVersion
	contractingSubjectID model.ExternalSubjectID
	ExternalMerchantID   model.ExternalMerchantID   `json:"external_merchant_id"`
	TradeName            string                     `json:"trade_name"`
	CommercialStatus     merchant.OperationalStatus `json:"commercial_status"`
	AggregateVersion     int64                      `json:"aggregate_version"`
	CapturedAt           time.Time                  `json:"captured_at"`
	Outlets              []outletSnapshot           `json:"outlets"`
	RequestedChannels    []model.PurchaseChannel    `json:"requested_channels"`
}

// fetchReferenceSnapshot reads current commercial facts outside the write
// transaction. Request scope and eligibility remain owned by BNPL.
func (uc *UseCase) fetchReferenceSnapshot(
	ctx context.Context,
	id model.ExternalMerchantID,
	payload model.MerchantParticipationRequestPayload,
) (referenceSnapshot, error) {
	const op = "merchantparticipationuc.UseCase.fetchReferenceSnapshot"

	ref, err := uc.reference.GetMerchant(ctx, id)
	if err != nil {
		return referenceSnapshot{}, commercialReferenceError(err)
	}

	if ref.MerchantID != id || ref.AggregateVersion <= 0 || !ref.CommercialStatus.IsValid() {
		return referenceSnapshot{}, commercialReferenceError(fmt.Errorf("%s: invalid Merchant reference: %w", op, merchant.ErrProtocolFailure))
	}

	merchantObservation := ref.VersionObservation()
	if err := uc.rememberReference(ctx, func(ctx context.Context, q repo.MerchantReferenceVersionTxQueryer) (bool, error) {
		floor, err := q.Observe(ctx, merchantObservation)
		return floor <= ref.AggregateVersion, err
	}); err != nil {
		return referenceSnapshot{}, err
	}

	if ref.CommercialStatus != merchant.OperationalStatusActive {
		return referenceSnapshot{}, cerr.Conflict(fmt.Errorf("merchant is not commercially active"))
	}

	snapshot := referenceSnapshot{
		merchantObservation:  merchantObservation,
		contractingSubjectID: ref.ContractingSubjectID, ExternalMerchantID: id, TradeName: strings.TrimSpace(ref.TradeName),
		CommercialStatus: ref.CommercialStatus, AggregateVersion: ref.AggregateVersion,
		Outlets:           make([]outletSnapshot, 0, len(payload.RequestedExternalOutletIDs)),
		RequestedChannels: slices.Clone(payload.RequestedPurchaseChannels),
	}
	for _, outletID := range payload.RequestedExternalOutletIDs {
		outlet, err := uc.reference.GetOutlet(ctx, id, outletID)
		if err != nil {
			return referenceSnapshot{}, commercialReferenceError(err)
		}

		if outlet.MerchantID != id || outlet.OutletID != outletID || !outlet.ValidVersions() || !outlet.Status.IsValid() {
			return referenceSnapshot{}, commercialReferenceError(fmt.Errorf("%s: invalid Outlet reference: %w", op, merchant.ErrProtocolFailure))
		}

		if outlet.Versions.MerchantAggregateVersion > 0 && outlet.Versions.MerchantAggregateVersion != ref.AggregateVersion {
			return referenceSnapshot{}, commercialReferenceError(repo.ErrStaleMerchantReference)
		}

		evidence := outlet.Evidence()
		if err := uc.rememberReference(ctx, evidence.ObserveVersions); err != nil {
			return referenceSnapshot{}, err
		}

		if outlet.Status != merchant.OperationalStatusActive || outlet.OrderPreparationOnly {
			return referenceSnapshot{}, cerr.Conflict(fmt.Errorf("requested outlet is not commercially eligible for sales"))
		}

		if !slices.ContainsFunc(payload.RequestedPurchaseChannels, outlet.SupportsChannel) {
			return referenceSnapshot{}, cerr.Conflict(fmt.Errorf("requested outlet supports none of the requested channels"))
		}

		presences := slices.Clone(outlet.Presences)
		slices.Sort(presences)
		snapshot.Outlets = append(snapshot.Outlets, outletSnapshot{
			referenceFingerprint: evidence.OutletFingerprint,
			OutletID:             outletID, MerchantID: id, Status: outlet.Status,
			AggregateVersion: outlet.AggregateVersion, MerchantVersion: ref.AggregateVersion,
			Presences: presences, OrderPreparationOnly: outlet.OrderPreparationOnly,
		})
	}

	snapshot.CapturedAt = uc.clock.Now().UTC()
	return snapshot, nil
}

// rememberReference independently commits valid knowledge, even when the
// commercial result denies participation or a later write rolls back. Stale
// observations cannot erase a newer official Reference version.
func (uc *UseCase) rememberReference(ctx context.Context, observe func(context.Context, repo.MerchantReferenceVersionTxQueryer) (bool, error)) error {
	var fresh bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var e error
			versionsQ := uc.versions.Tx(tx)
			fresh, e = observe(ctx, versionsQ)
			return e
		})
	})
	if err != nil {
		return commercialReferenceError(err)
	}

	if !fresh {
		return commercialReferenceError(repo.ErrStaleMerchantReference)
	}

	return nil
}

func commercialReferenceError(err error) error {
	const op = "merchantparticipationuc.commercialReferenceError"

	switch {
	case errors.Is(err, merchant.ErrReferenceNotFound):
		return cerr.ResourceNotFound(fmt.Errorf("%s: commercial reference not found: %w", op, err))

	default:
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: commercial reference temporarily unavailable: %w", op, err))
	}
}

// requireCurrent holds aggregate version floors until the business mutation
// commits. Ordering is always merchant first, then sorted outlet IDs.
func (s referenceSnapshot) requireCurrent(ctx context.Context, q repo.MerchantReferenceVersionTxQueryer) error {
	floor, err := q.Observe(ctx, s.merchantObservation)
	if err != nil {
		return commercialReferenceError(err)
	}

	if floor > s.AggregateVersion {
		return commercialReferenceError(repo.ErrStaleMerchantReference)
	}

	for _, row := range s.Outlets {
		floor, err := q.Observe(ctx, repo.MerchantReferenceVersion{
			MerchantID:           s.ExternalMerchantID,
			OutletID:             row.OutletID,
			Version:              row.AggregateVersion,
			ReferenceFingerprint: row.referenceFingerprint,
		})
		if err != nil {
			return commercialReferenceError(err)
		}

		if floor > row.AggregateVersion {
			return commercialReferenceError(repo.ErrStaleMerchantReference)
		}
	}

	return nil
}

func (uc *UseCase) currentReviewReference(ctx context.Context, requestID model.MerchantParticipationRequestID) (snapshot referenceSnapshot, err error) {
	var request model.MerchantParticipationRequest
	err = uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		var readErr error
		requestsQ := uc.requests.Conn(c)
		request, readErr = requestsQ.GetByID(ctx, requestID)
		return readErr
	})
	if err != nil {
		return snapshot, err
	}

	payload := canonicalPayload(request.Payload)
	return uc.fetchReferenceSnapshot(ctx, request.ExternalMerchantID, payload)
}

func (uc *UseCase) recordReferenceEvidence(ctx context.Context, tx repo.Tx, decision model.Decision, snapshot referenceSnapshot) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}

	evidenceQ := uc.evidence.Tx(tx)
	return evidenceQ.InsertDecisionReason(ctx, model.DecisionReason{
		DecisionID: decision.ID, Sequence: 1, Code: model.MerchantParticipationApprovedDecisionReason,
		RuleCode: "merchant_commercial_reference", RuleVersion: "v1", Outcome: "passed",
		Evidence: raw, CreatedAt: decision.DecidedAt,
	})
}
