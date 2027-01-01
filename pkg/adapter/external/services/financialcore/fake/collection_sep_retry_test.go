//go:build development

package fake_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCollectionBoundReleaseFencesRootAndReplaysReceipt(t *testing.T) {
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	c, err := financialcorefake.New(financialcorefake.Config{CollectionOutcome: "starting"}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, c, clk.Now())
	input := external.CreateInput{Plan: plan, IdempotencyKey: "create", ProviderCode: "sep", URLs: collectionURLs()}
	first, err := c.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, external.Starting, first.Status)
	require.NotEmpty(t, first.PaymentSessionID)
	next := input
	next.Plan.ID = uuid.New()
	next.IdempotencyKey = "competing"
	_, err = c.Create(ctx, next)
	require.Error(t, err)
	clk.Time = clk.Time.Add(10 * time.Minute)
	stored, err := c.GetByID(ctx, first.CollectionPaymentID)
	require.NoError(t, err)
	require.NoError(t, stored.ValidateReleaseEvidence())
	require.Equal(t, first.PaymentIntentID, stored.PaymentIntentID)
	require.Equal(t, first.PaymentAttemptID, stored.PaymentAttemptID)
	require.Equal(t, first.PaymentSessionID, stored.PaymentSessionID)
	require.Empty(t, stored.PaymentLink)
	clk.Time = clk.Time.Add(time.Minute)
	replay, err := c.Create(ctx, input)
	require.NoError(t, err)
	require.Equal(t, stored, replay)
	require.NoError(t, replay.ValidateReleaseEvidence())
	successor, err := c.Create(ctx, next)
	require.NoError(t, err)
	require.NotEqual(t, first.CollectionPaymentID, successor.CollectionPaymentID)
	require.NotEqual(t, first.PaymentIntentID, successor.PaymentIntentID)
}

func TestCollectionSEPAdmissionAndReplacementKeepHistoricalReceipt(t *testing.T) {
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	c, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, c, clk.Now())
	a, err := c.Create(ctx, external.CreateInput{Plan: plan, IdempotencyKey: "original", ProviderCode: "sep", URLs: collectionURLs()})
	require.NoError(t, err)
	identity := external.ReleaseInput{CollectionPaymentID: a.CollectionPaymentID, SnapshotRevision: 1}
	consent := model.SepRetryConsent{OperationID: uuid.New(), Confirmed: true, Mode: model.SepRetryNeverDispatched, DisclosureVersion: model.SepRetryNeverDispatched.DisclosureVersion(), EvidenceSHA256: strings.Repeat("a", 64)}
	input := external.AdmitSepRetryInput{ReleaseInput: identity, PreviousPaymentIntentID: a.PaymentIntentID, PreviousPaymentAttemptID: a.PaymentAttemptID, Consent: consent}
	_, err = c.AdmitCollectionSepRetry(ctx, input)
	require.Error(t, err, "no provider proof")
	require.NoError(t, c.SetCollectionSEPVerifyEvidence(a.CollectionPaymentID, a.PaymentIntentID, a.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	admit, err := c.AdmitCollectionSepRetry(ctx, input)
	require.NoError(t, err)
	require.NoError(t, admit.ValidateScope(identity.CollectionPaymentID, 1, a.PaymentIntentID, a.PaymentAttemptID, consent.Mode))
	replacement := external.StartSepReplacementInput{ReleaseInput: identity, AdmissionID: admit.ID, PreviousPaymentIntentID: a.PaymentIntentID, PreviousPaymentAttemptID: a.PaymentAttemptID, Mode: consent.Mode, ProviderCode: "sep", URLs: collectionURLs(), IdempotencyKey: "replace"}
	b, err := c.StartCollectionSepReplacement(ctx, replacement)
	require.NoError(t, err)
	require.NoError(t, b.Validate(replacement))
	replay, err := c.StartCollectionSepReplacement(ctx, replacement)
	require.NoError(t, err)
	require.True(t, replay.ReusedIdempotentResult)
	require.Equal(t, b.PaymentIntentID, replay.PaymentIntentID)
	require.NoError(t, c.RecordCollectionSEPAccounting(a.CollectionPaymentID, a.PaymentIntentID, a.PaymentAttemptID))
	posted, err := c.GetByID(ctx, a.CollectionPaymentID)
	require.NoError(t, err)
	require.True(t, posted.IsAuthoritativelySettled())
	require.NoError(t, external.VerifyPostedAllocations(plan, posted))
	require.Equal(t, b.PaymentIntentID, posted.PaymentIntentID)
	require.Equal(t, a.PaymentIntentID, posted.ReceiptFirstAccounting.AppliedPaymentIntentID)
	require.True(t, posted.SepRetryLineage.PredecessorCollected)
	require.Error(t, c.RecordCollectionSEPAccounting(a.CollectionPaymentID, b.PaymentIntentID, b.PaymentAttemptID))
	again, err := c.GetByID(ctx, a.CollectionPaymentID)
	require.NoError(t, err)
	require.Equal(t, posted.ReceiptFirstAccounting, again.ReceiptFirstAccounting)
}
