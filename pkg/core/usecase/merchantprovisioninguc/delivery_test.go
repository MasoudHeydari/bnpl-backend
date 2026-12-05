package merchantprovisioninguc_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantprovisioninguc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

type fakeMerchantClient struct {
	reference merchant.Reference
	reports   []merchant.Progress
	reportErr error
}

func (f *fakeMerchantClient) GetParticipation(context.Context, model.MerchantParticipationRequestID) (merchant.Reference, error) {
	return f.reference, nil
}

func (f *fakeMerchantClient) ReportProgress(_ context.Context, p merchant.Progress) (merchant.Snapshot, error) {
	f.reports = append(f.reports, p)
	if f.reportErr != nil {
		return merchant.Snapshot{}, f.reportErr
	}

	return merchant.Snapshot{
		RequestID:           p.RequestID,
		BusinessLine:        "bnpl",
		Status:              p.Status,
		DeclarationRevision: p.DeclarationRevision,
		Issues:              p.Issues,
		OwnerVersion:        p.OwnerVersion,
		AccountReference:    p.AccountReference,
	}, nil
}

func TestDeliverDue_StaleFinishIsExpectedConcurrency(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	participation := mock.NewMerchantParticipation(t)
	participationTx := mock.NewMerchantParticipationTxQueryer(t)
	participationConn := mock.NewMerchantParticipationQueryer(t)
	inbox := mock.NewInbox(t)
	merchantProfile := mock.NewMerchantProfile(t)
	client := &fakeMerchantClient{}

	claimed := model.MerchantParticipation{
		RequestID:           model.MerchantParticipationRequestID(uuid.New()),
		ApplicationID:       model.MerchantApplicationID(uuid.New()),
		MerchantID:          model.ExternalMerchantID(uuid.New()),
		EventID:             uuid.NewString(),
		OwnerVersion:        1,
		DeclarationRevision: 1,
		ProgressStatus:      model.MerchantParticipationChangesRequested,
		AttemptCount:        1,
		LockVersion:         17,
		Issues:              []model.MerchantParticipationIssue{{Field: "currency", Code: "required", Message: "x"}},
	}

	var finishCalls int
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, conn)
		}).Times(4)
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.TxHandler) error {
			return fn(ctx, tx)
		}).Times(3)
	participation.EXPECT().Tx(tx).Return(participationTx).Times(3)
	participation.EXPECT().Conn(conn).Return(participationConn).Once()
	participationTx.EXPECT().ClaimDue(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(claimed, nil).Once()
	participationTx.EXPECT().Finish(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(_ context.Context, result repo.MerchantProgressDeliveryResult) error {
			finishCalls++
			require.Equal(t, "delivered", result.Status)
			require.Equal(t, claimed.LockVersion, result.LockVersion)
			return repo.ErrStaleProgressClaim
		}).Once()
	participationTx.EXPECT().ClaimDue(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(model.MerchantParticipation{}, cerr.ResourceNotFound(nil)).Once()
	participationConn.EXPECT().CountBlockedWithPendingSuccessors(testifymock.Anything).
		Return(int64(0), nil).Once()

	uc, err := merchantprovisioninguc.New(
		pool,
		inbox,
		participation,
		merchantProfile,
		client,
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		uuidgen.New(),
		lognoop.New(),
		metricsnoop.New(),
	)
	require.NoError(t, err)
	wireManagedPolicies(t, uc)
	require.NoError(t, uc.DeliverDue(context.Background()))
	require.Equal(t, 1, finishCalls)
	require.Len(t, client.reports, 1)
}

func TestDeliverDue_RetryExhaustionBlocks(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	participation := mock.NewMerchantParticipation(t)
	participationTx := mock.NewMerchantParticipationTxQueryer(t)
	participationConn := mock.NewMerchantParticipationQueryer(t)
	client := &fakeMerchantClient{reportErr: context.DeadlineExceeded}

	claimed := model.MerchantParticipation{
		RequestID:           model.MerchantParticipationRequestID(uuid.New()),
		ApplicationID:       model.MerchantApplicationID(uuid.New()),
		MerchantID:          model.ExternalMerchantID(uuid.New()),
		EventID:             uuid.NewString(),
		OwnerVersion:        1,
		DeclarationRevision: 1,
		ProgressStatus:      model.MerchantParticipationChangesRequested,
		AttemptCount:        12,
		LockVersion:         24,
		Issues:              []model.MerchantParticipationIssue{{Field: "currency", Code: "required", Message: "x"}},
	}

	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, conn)
		}).Times(4)
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.TxHandler) error {
			return fn(ctx, tx)
		}).Times(3)
	participation.EXPECT().Tx(tx).Return(participationTx).Times(3)
	participation.EXPECT().Conn(conn).Return(participationConn).Once()
	participationTx.EXPECT().ClaimDue(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(claimed, nil).Once()
	participationTx.EXPECT().Finish(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(_ context.Context, result repo.MerchantProgressDeliveryResult) error {
			require.Equal(t, "blocked", result.Status)
			require.Equal(t, "merchant_retry_exhausted", result.Reason)
			require.Equal(t, claimed.LockVersion, result.LockVersion)
			return nil
		}).Once()
	participationTx.EXPECT().ClaimDue(testifymock.Anything, testifymock.Anything, testifymock.Anything).
		Return(model.MerchantParticipation{}, cerr.ResourceNotFound(nil)).Once()
	participationConn.EXPECT().CountBlockedWithPendingSuccessors(testifymock.Anything).
		Return(int64(1), nil).Once()

	uc, err := merchantprovisioninguc.New(
		pool,
		mock.NewInbox(t),
		participation,
		mock.NewMerchantProfile(t),
		client,
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		uuidgen.New(),
		lognoop.New(),
		metricsnoop.New(),
	)
	require.NoError(t, err)
	wireManagedPolicies(t, uc)
	require.NoError(t, uc.DeliverDue(context.Background()))
}

func TestRequeueBlockedDelivery_PreservesIdentity(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	participation := mock.NewMerchantParticipation(t)
	participationTx := mock.NewMerchantParticipationTxQueryer(t)
	requestID := model.MerchantParticipationRequestID(uuid.New())
	ownerVersion := int64(2)

	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, conn)
		}).Once()
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.TxHandler) error {
			return fn(ctx, tx)
		}).Once()
	participation.EXPECT().Tx(tx).Return(participationTx).Once()
	participationTx.EXPECT().RequeueBlocked(
		testifymock.Anything,
		requestID,
		ownerVersion,
		testifymock.Anything,
		"operator_requeue",
	).Return(nil).Once()

	uc, err := merchantprovisioninguc.New(
		pool,
		mock.NewInbox(t),
		participation,
		mock.NewMerchantProfile(t),
		&fakeMerchantClient{},
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		uuidgen.New(),
		lognoop.New(),
		metricsnoop.New(),
	)
	require.NoError(t, err)
	wireManagedPolicies(t, uc)
	require.NoError(t, uc.RequeueBlockedDelivery(context.Background(), requestID, ownerVersion))
}

// wireManagedPolicies satisfies the mandatory Runtime requirement with an
// explicit fixture seeded with the compiled onboarding terms. Delivery paths do
// not resolve policy, but the use case must still be fully wired.
func wireManagedPolicies(t *testing.T, uc *merchantprovisioninguc.UseCase) {
	t.Helper()

	runtime := managedpolicyfixture.NewRuntime(
		t,
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		managedpolicyfixture.WithMerchantProvisioning(),
	)
	require.NoError(t, uc.WithManagedPolicies(runtime))
}

func TestWithManagedPolicies_RequiresRuntime(t *testing.T) {
	t.Parallel()

	uc, err := merchantprovisioninguc.New(
		mock.NewPool(t),
		mock.NewInbox(t),
		mock.NewMerchantParticipation(t),
		mock.NewMerchantProfile(t),
		&fakeMerchantClient{},
		adapterclock.NewFixed(time.Now().UTC(), time.UTC),
		uuidgen.New(),
		lognoop.New(),
		metricsnoop.New(),
	)
	require.NoError(t, err)
	require.Error(t, uc.WithManagedPolicies(nil))
}
