package merchant

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdmissionEvidence is the coherent Reference response used for an origination.
// Its versions must be checked again inside the local write transaction.
type AdmissionEvidence struct {
	MerchantID           model.ExternalMerchantID
	OutletID             model.ExternalOutletID
	Versions             ReferenceVersions
	OutletFingerprint    string
	MerchantFingerprint  string
	ContractingSubjectID model.ExternalSubjectID
}

// Covers prevents reuse of a Reference response for a different selling point.
func (e AdmissionEvidence) Covers(merchantID model.ExternalMerchantID, outletID model.ExternalOutletID) bool {
	return !e.MerchantID.IsZero() && !e.OutletID.IsZero() && e.MerchantID == merchantID && e.OutletID == outletID &&
		e.Versions.MerchantAggregateVersion > 0 && e.Versions.OutletAggregateVersion > 0
}

// Evidence returns the aggregate identities and versions from one coherent read.
func (r OutletRef) Evidence() AdmissionEvidence {
	return AdmissionEvidence{MerchantID: r.MerchantID, OutletID: r.OutletID, Versions: r.Versions,
		OutletFingerprint: r.fingerprint(),
	}
}

// ObserveVersions records all dimensions in a consistent lock order. It returns
// false for stale data, but still records newer dimensions of that observation.
func (e AdmissionEvidence) ObserveVersions(ctx context.Context, q repo.MerchantReferenceVersionTxQueryer) (bool, error) {
	const op = "merchant.AdmissionEvidence.ObserveVersions"
	observations := make([]repo.MerchantReferenceVersion, 0, 2)
	if e.Versions.MerchantAggregateVersion > 0 {
		observations = append(observations, repo.MerchantReferenceVersion{
			MerchantID:           e.MerchantID,
			Version:              e.Versions.MerchantAggregateVersion,
			ReferenceFingerprint: e.MerchantFingerprint,
		})
	}

	observations = append(observations, repo.MerchantReferenceVersion{
		MerchantID:           e.MerchantID,
		OutletID:             e.OutletID,
		Version:              e.Versions.OutletAggregateVersion,
		ReferenceFingerprint: e.OutletFingerprint,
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

// VersionObservation records Merchant-owned facts independently of Outlet state.
func (m MerchantRef) VersionObservation() repo.MerchantReferenceVersion {
	return repo.MerchantReferenceVersion{MerchantID: m.MerchantID, Version: m.AggregateVersion, ReferenceFingerprint: m.fingerprint()}
}

func (m MerchantRef) fingerprint() string {
	// Only the authoritative wire response has a validated observation time.
	// Time changes do not change the facts and are excluded from the hash.
	if m.ObservedAt.IsZero() {
		return ""
	}

	return factFingerprint(fmt.Sprintf("%q %q %q", m.ContractingSubjectID.String(), m.TradeName, m.CommercialStatus))
}

func (r OutletRef) fingerprint() string {
	if r.ObservedAt.IsZero() {
		return ""
	}

	presences := slices.Clone(r.Presences)
	slices.Sort(presences)
	return factFingerprint(fmt.Sprintf("%q %q %t %q %q", r.DisplayName, r.Status, r.OrderPreparationOnly, presences, r.VirtualPresenceAttestation))
}

func factFingerprint(facts string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(facts)))
}
