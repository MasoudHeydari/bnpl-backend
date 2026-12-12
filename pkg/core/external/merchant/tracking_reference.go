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

	if ref.MerchantID != merchantID || ref.OutletID != outletID || !ref.ValidVersions() {
		return OutletRef{}, fmt.Errorf("%s: invalid reference: %w", op, ErrBlocked)
	}

	var fresh bool
	err = r.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var observeErr error
			fresh, observeErr = ref.Evidence().ObserveVersions(ctx, r.versions.Tx(tx))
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
