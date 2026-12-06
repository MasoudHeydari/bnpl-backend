package merchant

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdmissionEvidence is the coherent Reference response used for an origination.
// Its versions must be checked again inside the local write transaction.
type AdmissionEvidence struct {
	MerchantID model.ExternalMerchantID
	OutletID   model.ExternalOutletID
	Versions   ReferenceVersions
}

// Covers prevents reuse of a Reference response for a different selling point.
func (e AdmissionEvidence) Covers(merchantID model.ExternalMerchantID, outletID model.ExternalOutletID) bool {
	return !e.MerchantID.IsZero() && !e.OutletID.IsZero() && e.MerchantID == merchantID && e.OutletID == outletID &&
		e.Versions.MerchantAggregateVersion >= 0 && e.Versions.OutletAggregateVersion > 0
}

// Evidence returns the aggregate identities and versions from one coherent read.
func (r OutletRef) Evidence() AdmissionEvidence {
	return AdmissionEvidence{MerchantID: r.MerchantID, OutletID: r.OutletID, Versions: r.Versions}
}

// ObserveVersions records all dimensions in a consistent lock order. It returns
// false for stale data, but still records newer dimensions of that observation.
func (e AdmissionEvidence) ObserveVersions(ctx context.Context, q repo.MerchantReferenceVersionTxQueryer) (bool, error) {
	const op = "merchant.AdmissionEvidence.ObserveVersions"
	observations := make([]repo.MerchantReferenceVersion, 0, 2)
	if e.Versions.MerchantAggregateVersion > 0 {
		observations = append(observations, repo.MerchantReferenceVersion{
			MerchantID: e.MerchantID,
			Version:    e.Versions.MerchantAggregateVersion,
		})
	}

	observations = append(observations, repo.MerchantReferenceVersion{
		MerchantID: e.MerchantID,
		OutletID:   e.OutletID,
		Version:    e.Versions.OutletAggregateVersion,
	})

	fresh := true
	for _, observation := range observations {
		floor, err := q.Observe(ctx, observation)
		if err != nil {
			return false, fmt.Errorf("%s: %w", op, err)
		}

		fresh = fresh && observation.Version >= floor
	}

	return fresh, nil
}

// RequireCurrent holds the version locks until the origination transaction commits.
func (e AdmissionEvidence) RequireCurrent(ctx context.Context, q repo.MerchantReferenceVersionTxQueryer) error {
	const op = "merchant.AdmissionEvidence.RequireCurrent"
	fresh, err := e.ObserveVersions(ctx, q)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if !fresh {
		return fmt.Errorf("%s: %w", op, repo.ErrStaleMerchantReference)
	}

	return nil
}
