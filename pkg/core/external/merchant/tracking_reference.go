package merchant

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// TrackingReference records coherent outlet observations, including denials,
// before returning to an admission caller. No network call is made in a Tx.
// The caller still checks the returned evidence inside its write transaction.
type TrackingReference struct {
	ReferenceClient
	pool     repo.Pool
	versions repo.MerchantReferenceVersions
}

// NewTrackingReference wraps the admission client with durable observations.
func NewTrackingReference(client ReferenceClient, pool repo.Pool, versions repo.MerchantReferenceVersions) (*TrackingReference, error) {
	const op = "merchant.NewTrackingReference"
	if client == nil || pool == nil || versions == nil {
		return nil, fmt.Errorf("%s: client, pool and versions required", op)
	}

	return &TrackingReference{ReferenceClient: client, pool: pool, versions: versions}, nil
}

// GetOutlet records both positive and negative observations before returning.
func (r *TrackingReference) GetOutlet(ctx context.Context, merchantID model.ExternalMerchantID, outletID model.ExternalOutletID) (OutletRef, error) {
	const op = "merchant.TrackingReference.GetOutlet"
	ref, err := r.ReferenceClient.GetOutlet(ctx, merchantID, outletID)
	if err != nil {
		return OutletRef{}, fmt.Errorf("%s: %w", op, err)
	}

	if ref.MerchantID != merchantID || ref.OutletID != outletID || !ref.ValidVersions() || !ref.Status.IsValid() {
		return OutletRef{}, fmt.Errorf("%s: invalid reference: %w", op, ErrProtocolFailure)
	}

	var fresh bool
	err = r.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var observeErr error
			versionsQ := r.versions.Tx(tx)
			fresh, observeErr = ref.Evidence().ObserveVersions(ctx, versionsQ)
			return observeErr
		})
	})
	if err != nil {
		return OutletRef{}, fmt.Errorf("%s: observe versions: %w", op, err)
	}

	if !fresh {
		return OutletRef{}, fmt.Errorf("%s: %w", op, repo.ErrStaleMerchantReference)
	}

	return ref, nil
}

// GetMerchant records observations of every commercial status, including
// suspensions and closures, before an admission caller can use the result.
func (r *TrackingReference) GetMerchant(ctx context.Context, merchantID model.ExternalMerchantID) (MerchantRef, error) {
	const op = "merchant.TrackingReference.GetMerchant"
	ref, err := r.ReferenceClient.GetMerchant(ctx, merchantID)
	if err != nil {
		return MerchantRef{}, fmt.Errorf("%s: %w", op, err)
	}

	if ref.MerchantID != merchantID || ref.AggregateVersion <= 0 || !ref.CommercialStatus.IsValid() {
		return MerchantRef{}, fmt.Errorf("%s: invalid reference: %w", op, ErrProtocolFailure)
	}

	var floor int64
	err = r.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var observeErr error
			versionsQ := r.versions.Tx(tx)
			floor, observeErr = versionsQ.Observe(ctx, ref.VersionObservation())
			return observeErr
		})
	})
	if err != nil {
		return MerchantRef{}, fmt.Errorf("%s: observe version: %w", op, err)
	}

	if floor > ref.AggregateVersion {
		return MerchantRef{}, fmt.Errorf("%s: %w", op, repo.ErrStaleMerchantReference)
	}

	return ref, nil
}
