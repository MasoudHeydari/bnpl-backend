//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/stretchr/testify/require"
)

// A rollout overlapping real PostgreSQL assignments and a draft proves that
// publication/activation admit only current while execution retains history.
func TestPostgreSQLPolicyMaker_VersionedCollectionsExecution(t *testing.T) {
	f := newPolicyFixture(t)
	const terms = `{"default_after_days":90,"late_fee_rate_numerator":100}`
	familyV1 := collectionsv3.Family()
	oldPolicy, oldVersion := f.newPublished(t, familyV1.Code, terms)
	f.mustActivate(
		t,
		oldVersion,
		"global",
		"*",
		10,
	)
	oldDraftPolicy, oldDraftVersion := f.newDraft(t, familyV1.Code, terms, uuid.New())
	f.clock.Advance(time.Minute)

	familyV2 := familyV1
	familyV2.EvaluatorVersion = "generation-2"
	familyV2.Factory = dynamicpolicy.Factory[collections.ManagedPolicy](func(ref policy.Ref, raw json.RawMessage, loc *time.Location) (collections.ManagedPolicy, error) {
		p, err := collectionsv3.NewConfigured(ref, loc, raw)
		if err != nil {
			return nil, err
		}

		return doubledLateFee{p}, nil
	})
	registry, err := dynamicpolicy.NewRegistryWithHistorical([]dynamicpolicy.Family{familyV2}, []dynamicpolicy.Family{familyV1})
	require.NoError(t, err)
	f.uc, err = policymanagementuc.New(
		f.pool,
		f.store,
		decisionrp.New(),
		f.clock,
		registry,
	)
	require.NoError(t, err)
	f.runtime, err = policymanagementuc.NewRuntime(f.store, registry, f.clock)
	require.NoError(t, err)

	currentFee := func() (uint64, error) {
		var fee uint64
		err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				p, err := f.runtime.CurrentCollections(ctx, tx, time.UTC)
				if err != nil {
					return err
				}

				fee = p.LateFee(100_000)
				return nil
			})
		})
		return fee, err
	}
	fee, err := currentFee()
	require.NoError(t, err)
	require.EqualValues(t, 100, fee, "existing active assignment runs its own generation")
	_, err = f.activate(
		oldVersion,
		"global",
		"*",
		50,
		uuid.New(),
	)
	require.Error(t, err, "retired versions cannot be activated again")
	_, err = f.uc.Publish(
		f.ctx,
		oldDraftPolicy,
		oldDraftVersion,
		policymanagementuc.PublishInput{CommandID: uuid.New(), ExpectedRevision: 1, Reason: "obsolete"},
		uuid.New(),
	)
	require.Error(t, err, "obsolete drafts cannot be published")

	_, newVersion := f.newPublished(t, familyV2.Code, terms)
	f.mustActivate(
		t,
		newVersion,
		"global",
		"*",
		20,
	)
	fee, err = currentFee()
	require.NoError(t, err)
	require.EqualValues(t, 200, fee, "the current policy uses the new executable")

	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		p, err := f.runtime.CollectionsTerms(
			ctx,
			conn,
			oldPolicy.String(),
			"1",
			time.UTC,
		)
		if err == nil {
			require.EqualValues(t, 100, p.LateFee(100_000), "identical historical config still runs original arithmetic")
		}

		return err
	})
	require.NoError(t, err)
}
