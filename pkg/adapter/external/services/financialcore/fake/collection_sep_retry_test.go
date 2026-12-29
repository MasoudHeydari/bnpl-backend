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

func TestCollectionUnstartedReleaseFencesRootAndReplaysReceipt(t *testing.T) {
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	c, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, c, clk.Now())
	p, err := c.Prepare(ctx, plan, "prepare")
	require.NoError(t, err)
	plan.ID = uuid.New()
	_, err = c.Prepare(ctx, plan, "competing")
	require.Error(t, err)
	i := external.ReleaseInput{CollectionPaymentID: p.CollectionPaymentID, SnapshotRevision: p.SnapshotRevision}
	r, err := c.ReleaseUnstarted(ctx, i)
	require.NoError(t, err)
	require.NoError(t, r.Validate(i))
	clk.Time = clk.Time.Add(time.Minute)
	replay, err := c.ReleaseUnstarted(ctx, i)
	require.NoError(t, err)
	require.Equal(t, r, replay)
	stored, err := c.GetByID(ctx, p.CollectionPaymentID)
	require.NoError(t, err)
	require.Equal(t, external.Released, stored.Status)
	require.Equal(t, r.ReleasedAt, *stored.ReservationReleasedAt)
	_, err = c.Start(ctx, p.CollectionPaymentID, "start", "sep", collectionURLs(), p.SnapshotRevision)
	require.Error(t, err)
	next, err := c.Prepare(ctx, plan, "new-root")
	require.NoError(t, err)
	_, err = c.Start(ctx, next.CollectionPaymentID, "start-new", "sep", collectionURLs(), next.SnapshotRevision)
	require.NoError(t, err)
	_, err = c.ReleaseUnstarted(ctx, external.ReleaseInput{CollectionPaymentID: next.CollectionPaymentID, SnapshotRevision: next.SnapshotRevision})
	require.Error(t, err)
}

func TestCollectionSEPAdmissionAndReplacementKeepHistoricalReceipt(t *testing.T) {
	ctx := context.Background()
	clk := &advancingClock{fixedClock()}
	c, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	plan := collectionPlan(t, c, clk.Now())
	p, err := c.Prepare(ctx, plan, "prepare")
	require.NoError(t, err)
	a, err := c.Start(ctx, p.CollectionPaymentID, "original", "sep", collectionURLs(), 1)
	require.NoError(t, err)
	identity := external.ReleaseInput{CollectionPaymentID: p.CollectionPaymentID, SnapshotRevision: 1}
	consent := model.SepRetryConsent{OperationID: uuid.New(), Confirmed: true, Mode: model.SepRetryNeverDispatched, DisclosureVersion: model.SepRetryNeverDispatched.DisclosureVersion(), EvidenceSHA256: strings.Repeat("a", 64)}
	input := external.AdmitSepRetryInput{ReleaseInput: identity, PreviousPaymentIntentID: a.PaymentIntentID, PreviousPaymentAttemptID: a.PaymentAttemptID, Consent: consent}
	_, err = c.AdmitCollectionSepRetry(ctx, input)
	require.Error(t, err, "no provider proof")
	require.NoError(t, c.SetCollectionSEPVerifyEvidence(p.CollectionPaymentID, a.PaymentIntentID, a.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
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
	require.NoError(t, c.RecordCollectionSEPAccounting(p.CollectionPaymentID, a.PaymentIntentID, a.PaymentAttemptID))
	posted, err := c.GetByID(ctx, p.CollectionPaymentID)
	require.NoError(t, err)
	require.True(t, posted.IsAuthoritativelySettled())
	require.NoError(t, external.VerifyPostedAllocations(plan, posted))
	require.Equal(t, b.PaymentIntentID, posted.PaymentIntentID)
	require.Equal(t, a.PaymentIntentID, posted.ReceiptFirstAccounting.AppliedPaymentIntentID)
	require.True(t, posted.SepRetryLineage.PredecessorCollected)
	require.Error(t, c.RecordCollectionSEPAccounting(p.CollectionPaymentID, b.PaymentIntentID, b.PaymentAttemptID))
	again, err := c.GetByID(ctx, p.CollectionPaymentID)
	require.NoError(t, err)
	require.Equal(t, posted.ReceiptFirstAccounting, again.ReceiptFirstAccounting)
}
