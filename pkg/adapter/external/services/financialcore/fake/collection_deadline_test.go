//go:build development

package fake_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type advancingClock struct {
	clock.Fixed
}

func TestCollectionDeadlineDoesNotRenewOnPrepareOrStartReplay(t *testing.T) {
	t.Parallel()

	const provider = "simulated"
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	client, err := financialcorefake.New(financialcorefake.Config{CollectionOutcome: "succeeded"}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())
	prepared, err := client.Prepare(ctx, plan, "prepare-1")
	require.NoError(t, err)
	urls := collectionURLs()

	clk.Time = clk.Time.Add(9 * time.Minute)
	_, err = client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-1",
		"",
		urls,
		1,
	)
	require.Error(t, err)

	started, err := client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-1",
		provider,
		urls,
		1,
	)
	require.NoError(t, err)
	require.NotEmpty(t, started.PaymentSessionID)
	require.Equal(t, collectionpayment.RequiresCustomerAction, started.Status)

	clk.Time = clk.Time.Add(time.Minute)
	replayed, err := client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-1",
		provider,
		urls,
		1,
	)
	require.NoError(t, err)
	require.Equal(t, collectionpayment.Expired, replayed.Status)
	require.Equal(t, started.PaymentSessionID, replayed.PaymentSessionID)
	require.False(t, replayed.IsAuthoritativelySettled())

	preparedReplay, err := client.Prepare(ctx, plan, "prepare-1")
	require.NoError(t, err)
	require.Equal(t, replayed.SnapshotRevision, preparedReplay.SnapshotRevision)
	require.Equal(t, collectionpayment.Expired, preparedReplay.Status)

	_, err = client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-2",
		provider,
		urls,
		preparedReplay.SnapshotRevision,
	)
	require.Error(t, err)
}

func TestCollectionReservesAndDebitsReceivableAcrossDistinctPlans(t *testing.T) {
	t.Parallel()

	const provider = "simulated"
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	client, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())

	first, err := client.Prepare(ctx, plan, "prepare-1")
	require.NoError(t, err)
	urls := collectionURLs()

	_, err = client.Start(
		ctx,
		first.CollectionPaymentID,
		"start-1",
		provider,
		urls,
		1,
	)
	require.NoError(t, err)

	// A different collection source with a different installment still cannot
	// spend the same aggregate receivable.
	plan.ID = uuid.New()
	plan.Items[0].InstallmentID = model.InstallmentID(uuid.New())
	competing, err := client.Prepare(ctx, plan, "prepare-2")
	require.NoError(t, err)
	_, err = client.Start(
		ctx,
		competing.CollectionPaymentID,
		"start-2",
		provider,
		urls,
		1,
	)
	require.Error(t, err)

	err = client.SetCollectionOutcome(first.CollectionPaymentID, collectionpayment.AccountingPending)
	require.NoError(t, err)
	clk.Time = clk.Time.Add(time.Hour)
	err = client.SetCollectionOutcome(first.CollectionPaymentID, collectionpayment.Succeeded)
	require.NoError(t, err)

	plan.ID = uuid.New()
	_, err = client.Prepare(ctx, plan, "prepare-3")
	require.ErrorContains(t, err, "exceeds outstanding")
}

func collectionURLs() collectionpayment.ReturnURLs {
	return collectionpayment.ReturnURLs{
		Success: "http://localhost/success",
		Failure: "http://localhost/failure",
		Cancel:  "http://localhost/cancel",
	}
}

func TestCollectionRejectsInventedFinancialEvidence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())

	plan.Items[0].Components[0].Allocations[0].RecognitionReference = uuid.NewString()
	_, err = client.Prepare(ctx, plan, "invalid-evidence")
	require.ErrorContains(t, err, "matching recognized receivable")

	plan = collectionPlan(t, client, clk.Now())
	plan.Items[0].Components[0].FinancialClaimID = ""
	_, err = client.Prepare(ctx, plan, "invalid-claim")
	require.ErrorContains(t, err, "matching recognized receivable")
}
