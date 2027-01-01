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

func TestCollectionDeadlineDoesNotRenewOnCreateReplay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	client, err := financialcorefake.New(financialcorefake.Config{CollectionOutcome: "succeeded"}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())
	input := collectionpayment.CreateInput{Plan: plan, IdempotencyKey: "create-1", ProviderCode: "simulated", URLs: collectionURLs()}
	invalid := input
	invalid.ProviderCode = ""
	_, err = client.Create(ctx, invalid)
	require.Error(t, err)
	_, err = client.GetBySource(ctx, plan.ID)
	require.Error(t, err, "no accepted collection on invalid settings")
	started, err := client.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, collectionpayment.RequiresCustomerAction, started.Status)
	require.NotEmpty(t, started.PaymentSessionID)
	clk.Time = clk.Time.Add(9 * time.Minute)
	replayed, err := client.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, started.AcceptedSnapshot, replayed.AcceptedSnapshot)
	clk.Time = clk.Time.Add(time.Minute)
	replayed, err = client.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, collectionpayment.Expired, replayed.Status)
	require.Equal(t, started.PaymentSessionID, replayed.PaymentSessionID)
	require.Equal(t, started.AcceptedSnapshot, replayed.AcceptedSnapshot)
	require.False(t, replayed.IsAuthoritativelySettled())
	input.IdempotencyKey = "create-2"
	_, err = client.Create(ctx, input)
	require.Error(t, err)
}

func TestCollectionReservesAndDebitsReceivableAcrossDistinctPlans(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	client, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())
	input := collectionpayment.CreateInput{Plan: plan, IdempotencyKey: "create-1", ProviderCode: "simulated", URLs: collectionURLs()}
	first, err := client.Create(ctx, input)
	require.NoError(t, err)
	plan.ID = uuid.New()
	plan.Items[0].InstallmentID = model.InstallmentID(uuid.New())
	input.Plan = plan
	input.IdempotencyKey = "create-2"
	_, err = client.Create(ctx, input)
	require.Error(t, err)
	_, err = client.GetBySource(ctx, plan.ID)
	require.Error(t, err, "reservation rejection is atomic")
	require.NoError(t, client.SetCollectionOutcome(first.CollectionPaymentID, collectionpayment.AccountingPending))
	clk.Time = clk.Time.Add(time.Hour)
	require.NoError(t, client.SetCollectionOutcome(first.CollectionPaymentID, collectionpayment.Succeeded))
	input.Plan.ID = uuid.New()
	input.IdempotencyKey = "create-3"
	_, err = client.Create(ctx, input)
	require.ErrorContains(t, err, "insufficient unreserved receivable")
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
	_, err = client.Create(ctx, collectionpayment.CreateInput{Plan: plan, IdempotencyKey: "invalid-evidence", ProviderCode: "simulated", URLs: collectionURLs()})
	require.ErrorContains(t, err, "matching recognized receivable")

	plan = collectionPlan(t, client, clk.Now())
	plan.Items[0].Components[0].FinancialClaimID = ""
	_, err = client.Create(ctx, collectionpayment.CreateInput{Plan: plan, IdempotencyKey: "invalid-claim", ProviderCode: "simulated", URLs: collectionURLs()})
	require.ErrorContains(t, err, "matching recognized receivable")
}
