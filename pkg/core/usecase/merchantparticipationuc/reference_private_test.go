package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestReferenceSnapshotFencesExactPrivateObservations(t *testing.T) {
	t.Parallel()

	const merchantFingerprint = "synthetic-merchant-fingerprint"
	const outletFingerprint = "synthetic-outlet-fingerprint"

	ctx := context.Background()
	mid := model.ExternalMerchantID(uuid.New())
	oid := model.ExternalOutletID(uuid.New())
	sid := model.ExternalSubjectID(uuid.New())
	observation := repo.MerchantReferenceVersion{
		MerchantID:           mid,
		Version:              3,
		ReferenceFingerprint: merchantFingerprint,
	}
	outletObservation := repo.MerchantReferenceVersion{
		MerchantID:           mid,
		OutletID:             oid,
		Version:              7,
		ReferenceFingerprint: outletFingerprint,
	}
	snapshot := referenceSnapshot{
		merchantObservation:  observation,
		contractingSubjectID: sid,
		ExternalMerchantID:   mid,
		AggregateVersion:     3,
		Outlets: []outletSnapshot{{
			OutletID:             oid,
			MerchantID:           mid,
			AggregateVersion:     7,
			MerchantVersion:      3,
			referenceFingerprint: outletFingerprint,
		}},
	}

	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	require.NotContains(t, string(raw), sid.String())
	require.NotContains(t, string(raw), merchantFingerprint)
	require.NotContains(t, string(raw), outletFingerprint)

	versions := mock.NewMerchantReferenceVersionTxQueryer(t)
	versions.EXPECT().Observe(ctx, observation).Return(3, nil).Once()
	versions.EXPECT().Observe(ctx, outletObservation).Return(7, nil).Once()
	require.NoError(t, snapshot.requireCurrent(ctx, versions))

	versions.EXPECT().Observe(ctx, observation).Return(3, nil).Once()
	versions.EXPECT().Observe(ctx, outletObservation).Return(7, repo.ErrMerchantReferenceConflict).Once()
	err = snapshot.requireCurrent(ctx, versions)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.ErrorIs(t, err, repo.ErrMerchantReferenceConflict)
}
