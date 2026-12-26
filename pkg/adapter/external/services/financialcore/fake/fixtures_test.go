//go:build development

package fake_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	settlementfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/merchantsettlement/fake"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const sampleFixture = "../../../../../../configs/fakes/financial-core.yaml"

func TestFixtureCheckoutDistinguishesUnavailabilityFromCommittedLostResponse(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, clk, sampleFixture, "bnpl-local-lost-response")
	require.NoError(t, err)
	_, input := checkoutCommands(t, client, clk.Now())

	input.ProviderCode = "bnpl-local-unavailable"
	_, err = client.CreateCheckoutPayment(ctx, input)
	var failure *checkoutpayment.ClassifiedFailure
	require.ErrorAs(t, err, &failure)
	require.Equal(t, checkoutpayment.FailureClassTransient, failure.Class)

	input.ProviderCode = "" // The runtime default is part of the actual RPC request.
	_, err = client.CreateCheckoutPayment(ctx, input)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	replayed, err := client.CreateCheckoutPayment(ctx, input)
	require.NoError(t, err)
	require.NotEmpty(t, replayed.PaymentSessionID)
	require.True(t, replayed.ReusedIdempotentResult)

	conflicting := input
	conflicting.ProviderCode = "bnpl-local-unavailable"
	_, err = client.CreateCheckoutPayment(ctx, conflicting)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	statusInput := checkoutpayment.GetPaymentStatusInput{
		SourceType: input.SourceType, SourceID: input.SourceID,
		SourceVersion: input.SourceVersion, PaymentIntentID: replayed.PaymentIntentID,
	}
	pending, err := client.GetPaymentStatus(ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, checkoutpayment.RequiresActionPaymentStatus, pending.Status)
	require.NoError(t, client.SetCheckoutOutcome(replayed.PaymentIntentID, checkoutpayment.SucceededPaymentStatus))
	paid, err := client.GetPaymentStatus(ctx, statusInput)
	require.NoError(t, err)
	require.Equal(t, checkoutpayment.SucceededPaymentStatus, paid.Status)
	require.Equal(t, clk.Now(), paid.CompletedAt)
	require.Equal(t, pending.PaymentIntentID, paid.PaymentIntentID)

	statusInput.SourceID = uuid.NewString()
	_, err = client.GetPaymentStatus(ctx, statusInput)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestFixtureCollectionRequiresAccountingEvidence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, clk, sampleFixture, "")
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())
	prepared, err := client.Prepare(ctx, plan, "prepare-1")
	require.NoError(t, err)
	require.Equal(t, external.Prepared, prepared.Status)
	urls := external.ReturnURLs{
		Success: "http://localhost/success", Failure: "http://localhost/failure", Cancel: "http://localhost/cancel",
	}
	started, err := client.Start(ctx, prepared.CollectionPaymentID, "start-1", "bnpl-local-accounting-pending", urls, prepared.SnapshotRevision)
	require.NoError(t, err)
	require.Equal(t, external.RequiresCustomerAction, started.Status)
	pending, err := client.GetBySource(ctx, plan.ID)
	require.NoError(t, err)
	require.Equal(t, started.PaymentIntentID, pending.PaymentIntentID)
	require.Equal(t, external.AccountingPending, pending.Status)
	require.Equal(t, external.ProviderSucceeded, pending.ProviderOutcome)
	require.Empty(t, pending.PostedAllocations)
	require.False(t, pending.IsAuthoritativelySettled())

	require.NoError(t, client.SetCollectionOutcome(prepared.CollectionPaymentID, external.Succeeded))
	posted, err := client.GetByID(ctx, prepared.CollectionPaymentID)
	require.NoError(t, err)
	require.True(t, posted.IsAuthoritativelySettled())
	require.NoError(t, external.VerifyPostedAllocations(plan, posted))
	replay, err := client.Start(ctx, prepared.CollectionPaymentID, "start-1", "bnpl-local-accounting-pending", urls, prepared.SnapshotRevision)
	require.NoError(t, err)
	require.Equal(t, posted, replay)
}

func TestFixtureSettlementRequiresLocalEntitlement(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	authority, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, clk, sampleFixture, "")
	require.NoError(t, err)
	settlement, err := settlementfake.NewWithFixtures(clk, "succeeded", authority, sampleFixture)
	require.NoError(t, err)

	entitlement := checkoutpayment.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: uuid.NewString(),
		ExternalMerchantID: uuid.NewString(), ExternalCustomerID: uuid.NewString(),
		Currency: "IRR", MerchantPayableAmountMinor: 500, ReceivableAmountMinor: 500,
	}
	recognized, err := authority.RecordMerchantEntitlement(ctx, entitlement)
	require.NoError(t, err)
	input := merchantsettlement.ExecuteInput{
		SourceType: "bnpl_installment", SourceID: uuid.NewString(), IdempotencyKey: "settlement-1",
		ExternalMerchantID: entitlement.ExternalMerchantID, MerchantEntitlementID: uuid.NewString(),
		Currency: entitlement.Currency, NetAmountMinor: 400, DueAt: clk.Now().Add(time.Hour),
	}
	_, err = settlement.Execute(ctx, input)
	require.Error(t, err)
	input.MerchantEntitlementID = recognized.MerchantEntitlementID.String()
	executed, err := settlement.Execute(ctx, input)
	require.NoError(t, err)
	require.True(t, executed.Accepted)
	snapshot, err := settlement.GetStatus(ctx, merchantsettlement.GetStatusInput{InstructionID: executed.InstructionID})
	require.NoError(t, err)
	require.Equal(t, merchantsettlement.StatusAccepted, snapshot.Status)
	require.Nil(t, snapshot.SettledAt)

	replay, err := settlement.Execute(ctx, input)
	require.NoError(t, err)
	require.True(t, replay.ReusedIdempotentResult)
	require.Equal(t, executed.InstructionID, replay.InstructionID)
	require.Equal(t, executed.AttemptID, replay.AttemptID)
	input.SourceID, input.IdempotencyKey = uuid.NewString(), "settlement-2"
	input.NetAmountMinor = 101
	_, err = settlement.Execute(ctx, input)
	require.Error(t, err)
}

func TestFinancialFixtureCannotDeclareStaticSuccess(t *testing.T) {
	t.Parallel()

	require.NoError(t, financialcorefake.ValidateFixture(sampleFixture))
	data, err := os.ReadFile(sampleFixture)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "invalid-financial-core.yaml")
	const pending = "simulate:\n            outcome: pending"
	require.Contains(t, string(data), pending)
	invalid := strings.Replace(string(data), pending, "response: {}", 1)
	require.NoError(t, os.WriteFile(path, []byte(invalid), 0o600))
	require.ErrorContains(t, financialcorefake.ValidateFixture(path), "static response not allowed")
}

func TestFixtureSettlementReadinessUsesExplicitMerchantDestinations(t *testing.T) {
	client, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, fixedClock(), sampleFixture, "")
	require.NoError(t, err)
	merchant := model.ExternalMerchantID(uuid.MustParse("11111111-1111-4111-8111-111111111111"))
	destination, err := client.ReadSettlementDestination(t.Context(), merchant)
	require.NoError(t, err)
	require.Equal(t, "64bc227b-e390-4f13-bd9d-efe656bd11e2", destination.ID.String())
	require.EqualValues(t, 1, destination.Version)
	_, err = client.ReadSettlementDestination(t.Context(), model.ExternalMerchantID(uuid.New()))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}
