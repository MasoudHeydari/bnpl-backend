//go:build development

package fake_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutLostResponseReplayAndAuthoritativeRecognition(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{CheckoutOutcome: "lost_response"}, clk)
	require.NoError(t, err)
	obligation, command := checkoutCommands(t, client, clk.Now())

	_, err = client.CreateCheckoutPayment(ctx, command)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	replayed, err := client.CreateCheckoutPayment(ctx, command)
	require.NoError(t, err)
	require.True(t, replayed.ReusedIdempotentResult)
	require.NotEmpty(t, replayed.InvoiceID)
	require.Equal(t, checkoutpayment.RequiresActionPaymentStatus, replayed.Status)

	const duplicates = 24
	type replay struct {
		result checkoutpayment.CreateCheckoutPaymentResult
		err    error
	}

	results := make(chan replay, duplicates)
	var group sync.WaitGroup
	for range duplicates {
		group.Go(func() {
			result, err := client.CreateCheckoutPayment(ctx, command)
			results <- replay{result, err}
		})
	}

	group.Wait()
	close(results)
	for observed := range results {
		require.NoError(t, observed.err)
		require.Equal(t, replayed, observed.result)
	}

	conflicting := command
	conflicting.AmountMinor++
	_, err = client.CreateCheckoutPayment(ctx, conflicting)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	statusRequest := checkoutpayment.GetPaymentStatusInput{
		SourceType:      command.SourceType,
		SourceID:        command.SourceID,
		SourceVersion:   command.SourceVersion,
		PaymentIntentID: replayed.PaymentIntentID,
	}
	status, err := client.GetPaymentStatus(ctx, statusRequest)
	require.NoError(t, err)
	require.Equal(t, checkoutpayment.RequiresActionPaymentStatus, status.Status)
	require.True(t, status.CompletedAt.IsZero())

	entitlementInput := checkoutpayment.RecordMerchantEntitlementInput{
		SourceType:                   command.SourceType,
		SourceID:                     command.SourceID,
		SourceVersion:                command.SourceVersion,
		ExternalMerchantID:           obligation.ExternalMerchantID,
		ExternalCustomerID:           obligation.ExternalCustomerID,
		Currency:                     command.Currency,
		CollectedCashAmountMinor:     command.AmountMinor,
		ReceivableAmountMinor:        command.AmountMinor,
		MerchantPayableAmountMinor:   2 * command.AmountMinor,
		CollectedCashPaymentIntentID: replayed.PaymentIntentID,
	}
	_, err = client.RecordMerchantEntitlement(ctx, entitlementInput)
	require.Error(t, err)

	err = client.SetCheckoutOutcome(replayed.PaymentIntentID, checkoutpayment.SucceededPaymentStatus)
	require.NoError(t, err)
	status, err = client.GetPaymentStatus(ctx, statusRequest)
	require.NoError(t, err)
	require.Equal(t, checkoutpayment.SucceededPaymentStatus, status.Status)
	require.Equal(t, clk.Now(), status.CompletedAt)

	ent, err := client.RecordMerchantEntitlement(ctx, entitlementInput)
	require.NoError(t, err)
	entReplay, err := client.RecordMerchantEntitlement(ctx, entitlementInput)
	require.NoError(t, err)
	require.Equal(t, ent.MerchantEntitlementID, entReplay.MerchantEntitlementID)
	require.Equal(t, ent.RecognizedAt, entReplay.RecognizedAt)
	require.True(t, entReplay.ReusedIdempotentResult)
	err = client.SetCheckoutOutcome(replayed.PaymentIntentID, checkoutpayment.FailedPaymentStatus)
	require.Error(t, err)
}

func TestCheckoutUnavailableOrTimeoutDoesNotCommit(t *testing.T) {
	t.Parallel()

	for _, behavior := range []string{"timeout", "unavailable"} {
		t.Run(behavior, func(t *testing.T) {
			client, err := financialcorefake.New(financialcorefake.Config{CheckoutOutcome: behavior}, fixedClock())
			require.NoError(t, err)
			_, err = client.CreateCheckoutPayment(context.Background(), checkoutpayment.CreateCheckoutPaymentInput{})
			var classified *checkoutpayment.ClassifiedFailure
			require.ErrorAs(t, err, &classified)
			if behavior == "timeout" {
				require.Equal(t, checkoutpayment.FailureClassAmbiguous, classified.Class)
			} else {
				require.Equal(t, checkoutpayment.FailureClassTransient, classified.Class)
			}
		})
	}
}

func TestCollectionDoesNotReportProviderSuccessAsPosted(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{CollectionOutcome: "lost_response"}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, client, clk.Now())

	prepared, err := client.Prepare(ctx, plan, "prepare-1")
	require.NoError(t, err)
	require.Equal(t, external.Prepared, prepared.Status)
	require.EqualValues(t, 1, prepared.SnapshotRevision)

	urls := external.ReturnURLs{
		Success: "http://localhost/success",
		Failure: "http://localhost/failure",
		Cancel:  "http://localhost/cancel",
	}
	_, err = client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-1",
		"test",
		urls,
		1,
	)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	started, err := client.GetBySource(ctx, plan.ID)
	require.NoError(t, err)
	require.Equal(t, external.RequiresCustomerAction, started.Status)
	require.EqualValues(t, 1, started.SnapshotRevision)
	require.EqualValues(t, 2, started.AggregateRevision)
	require.NotEmpty(t, started.PaymentAttemptID)
	require.NotEqual(t, started.PaymentIntentID, started.PaymentAttemptID)
	require.NotEqual(t, started.PaymentSessionID, started.PaymentAttemptID)

	replayed, err := client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-1",
		"test",
		urls,
		1,
	)
	require.NoError(t, err)
	require.Equal(t, started, replayed)
	urls.Success = "http://localhost/changed"
	_, err = client.Start(
		ctx,
		prepared.CollectionPaymentID,
		"start-1",
		"test",
		urls,
		1,
	)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	err = client.SetCollectionOutcome(prepared.CollectionPaymentID, external.AccountingPending)
	require.NoError(t, err)
	pending, err := client.GetByID(ctx, prepared.CollectionPaymentID)
	require.NoError(t, err)
	require.EqualValues(t, 1, pending.SnapshotRevision)
	require.EqualValues(t, 3, pending.AggregateRevision)
	require.Equal(t, external.ProviderSucceeded, pending.ProviderOutcome)
	require.False(t, pending.IsAuthoritativelySettled())
	require.Empty(t, pending.PostedAllocations)

	err = client.SetCollectionOutcome(prepared.CollectionPaymentID, external.Succeeded)
	require.NoError(t, err)
	posted, err := client.GetByID(ctx, prepared.CollectionPaymentID)
	require.NoError(t, err)
	require.EqualValues(t, 1, posted.SnapshotRevision)
	require.EqualValues(t, 4, posted.AggregateRevision)
	require.Equal(t, started.PaymentAttemptID, posted.PaymentAttemptID)
	require.Equal(t, started.PaymentIntentID, posted.PaymentIntentID)
	require.Equal(t, started.PaymentSessionID, posted.PaymentSessionID)
	require.True(t, posted.IsAuthoritativelySettled())
	require.NoError(t, external.VerifyPostedAllocations(plan, posted))

	posted.PostedAllocations[0].AmountMinor = 1
	*posted.PostedAt = time.Time{}
	stored, err := client.GetByID(ctx, prepared.CollectionPaymentID)
	require.NoError(t, err)
	require.NoError(t, external.VerifyPostedAllocations(plan, stored))
}

func TestCancellationLostResponseDoesNotDuplicate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	client, err := financialcorefake.New(financialcorefake.Config{CancellationOutcome: "lost_response"}, fixedClock())
	require.NoError(t, err)
	contractID := uuid.New()
	entitlement, err := client.RecordMerchantEntitlement(ctx, checkoutpayment.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: contractID.String(),
		ExternalMerchantID: uuid.NewString(), ExternalCustomerID: uuid.NewString(),
		Currency: "IRR", ReceivableAmountMinor: 500, MerchantPayableAmountMinor: 500,
	})
	require.NoError(t, err)
	command := contractcancellation.FinancingCancellationCommand{
		SourceType: "bnpl_contract_cancellation", SourceID: uuid.NewString(), SourceVersion: 1,
		MerchantEntitlementID: entitlement.MerchantEntitlementID.String(),
		Expected:              contractcancellation.ExpectedCancellationEffects{Currency: model.IRRCurrency, PrincipalMinor: 500},
	}
	_, err = client.GetFinancingCancellationStatus(ctx, command)
	require.ErrorIs(t, err, contractcancellation.ErrReceiptNotFound)
	_, err = client.ApplyFinancingCancellation(ctx, command)
	require.ErrorIs(t, err, contractcancellation.ErrRetryableFailure)
	result, err := client.GetFinancingCancellationStatus(ctx, command)
	require.NoError(t, err)
	require.NoError(t, result.Validate(command))
	replay, err := client.ApplyFinancingCancellation(ctx, command)
	require.NoError(t, err)
	require.Equal(t, result, replay)
	command.Expected.PrincipalMinor++
	_, err = client.ApplyFinancingCancellation(ctx, command)
	require.ErrorIs(t, err, contractcancellation.ErrAmbiguousFailure)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

}

func checkoutCommands(
	t *testing.T,
	client *financialcorefake.Client,
	now time.Time,
) (checkoutpayment.PrepareCollectionObligationInput, checkoutpayment.CreateCheckoutPaymentInput) {
	t.Helper()

	version := int64(1)
	obligation := checkoutpayment.PrepareCollectionObligationInput{
		SourceType:         "bnpl_contract",
		SourceID:           uuid.NewString(),
		SourceVersion:      &version,
		ExternalMerchantID: uuid.NewString(),
		ExternalCustomerID: uuid.NewString(),
		Currency:           "IRR",
		AmountMinor:        500,
		Application:        checkoutpayment.PreRecognitionCashCollectionApplication,
		Description:        "Activation",
		DueAt:              now.Add(time.Hour),
	}
	ready, err := client.PrepareCollectionObligation(context.Background(), obligation)
	require.NoError(t, err)

	return obligation, checkoutpayment.CreateCheckoutPaymentInput{
		IdempotencyKey:         "payment-1",
		SourceType:             obligation.SourceType,
		SourceID:               obligation.SourceID,
		SourceVersion:          obligation.SourceVersion,
		PayerType:              checkoutpayment.PartyCustomer,
		PayerID:                obligation.ExternalCustomerID,
		PayeeType:              ready.PaymentRecipientType,
		PayeeID:                ready.PaymentRecipientID,
		AmountMinor:            obligation.AmountMinor,
		Currency:               obligation.Currency,
		CollectionObligationID: ready.CollectionObligationID,
		SuccessReturnURL:       "http://localhost/success",
		FailureReturnURL:       "http://localhost/failure",
		CancelReturnURL:        "http://localhost/cancel",
		Description:            "Checkout",
		ExpiresAt:              obligation.DueAt,
	}
}

func collectionPlan(t *testing.T, client *financialcorefake.Client, now time.Time) collectionpayment.Plan {
	t.Helper()

	merchantID := model.ExternalMerchantID(uuid.New())
	customerID := model.ExternalCustomerID(uuid.New())
	contractID := model.ContractID(uuid.New())
	entitlement, err := client.RecordMerchantEntitlement(context.Background(), checkoutpayment.RecordMerchantEntitlementInput{
		SourceType:                 "bnpl_contract",
		SourceID:                   contractID.String(),
		ExternalMerchantID:         merchantID.String(),
		ExternalCustomerID:         customerID.String(),
		Currency:                   "IRR",
		ReceivableAmountMinor:      500,
		MerchantPayableAmountMinor: 500,
	})
	require.NoError(t, err)
	recognitionID, err := client.RecognizedReceivableReference(entitlement.MerchantEntitlementID.String())
	require.NoError(t, err)
	require.NotEqual(t, entitlement.MerchantEntitlementID.String(), recognitionID)
	shareID := uuid.New()

	return collectionpayment.Plan{
		ID:                 uuid.New(),
		CustomerID:         model.CustomerID(uuid.New()),
		ExternalCustomerID: customerID,
		Currency:           "IRR",
		TotalMinor:         500,
		Description:        "Collection",
		Items: []collectionpayment.Item{{
			ID:                    uuid.New(),
			ContractID:            contractID,
			InstallmentID:         model.InstallmentID(uuid.New()),
			CreditAccountID:       model.CreditAccountID(uuid.New()),
			CreditKind:            model.PayInInstallmentsCreditKind,
			MerchantID:            merchantID,
			MerchantEntitlementID: entitlement.MerchantEntitlementID,
			FundingShares: []collectionpayment.FundingShare{{
				ID:                      shareID,
				Model:                   collectionpayment.FundingPlatform,
				Funder:                  collectionpayment.Party{Type: "platform"},
				FinancialRelationshipID: "funding-fixture",
			}},
			Components: []collectionpayment.Component{{
				ID:               uuid.New(),
				Kind:             collectionpayment.PrincipalComponent,
				FinancialClaimID: entitlement.MerchantEntitlementID.String(),
				Assessment: collectionpayment.Assessment{
					SourceType:      "fixture",
					SourceID:        "assessment",
					SourceVersion:   1,
					PolicyReference: "collection-policy",
					PolicyVersion:   "1",
					AssessedAt:      now,
				},
				GrossMinor: 500,
				NetMinor:   500,
				Allocations: []collectionpayment.Allocation{{
					ID:                   uuid.New(),
					Purpose:              collectionpayment.ReceivableRecoveryPurpose,
					BeneficiaryType:      "platform",
					AmountMinor:          500,
					RuleReference:        "collection-rule",
					RuleVersion:          "1",
					EntitlementReference: entitlement.MerchantEntitlementID.String(),
					RecognitionReference: recognitionID,
					FundingShareID:       &shareID,
				}},
			}},
		}},
	}
}

func fixedClock() clock.Fixed {
	return clock.NewFixed(time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC), time.UTC)
}

func TestCheckoutPendingConfigPreservesWireCompatibleNonterminalStates(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{CheckoutOutcome: "pending"}, clk)
	require.NoError(t, err)
	_, input := checkoutCommands(t, client, clk.Now())
	payment, err := client.CreateCheckoutPayment(ctx, input)
	require.NoError(t, err)
	query := checkoutpayment.GetPaymentStatusInput{
		SourceType:      input.SourceType,
		SourceID:        input.SourceID,
		SourceVersion:   input.SourceVersion,
		PaymentIntentID: payment.PaymentIntentID,
	}

	status, err := client.GetPaymentStatus(ctx, query)
	require.NoError(t, err)
	require.Equal(t, checkoutpayment.RequiresActionPaymentStatus, status.Status)
	require.True(t, status.CompletedAt.IsZero())

	err = client.SetCheckoutOutcome(payment.PaymentIntentID, checkoutpayment.ProcessingPaymentStatus)
	require.NoError(t, err)
	status, err = client.GetPaymentStatus(ctx, query)
	require.NoError(t, err)
	require.Equal(t, checkoutpayment.ProcessingPaymentStatus, status.Status)
	require.True(t, status.CompletedAt.IsZero())
}

func TestCheckoutFingerprintUsesFrozenWireProviderNotLocalMarker(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	_, command := checkoutCommands(t, client, clk.Now())
	command.ProviderCode = "selected-provider"
	first, err := client.CreateCheckoutPayment(ctx, command)
	require.NoError(t, err)

	command.ProviderCodeFrozen = true
	replayed, err := client.CreateCheckoutPayment(ctx, command)
	require.NoError(t, err)
	require.True(t, replayed.ReusedIdempotentResult)
	require.Equal(t, first.PaymentIntentID, replayed.PaymentIntentID)
	require.Equal(t, first.PaymentAttemptID, replayed.PaymentAttemptID)

	command.ProviderCode = "different-provider"
	_, err = client.CreateCheckoutPayment(ctx, command)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}
