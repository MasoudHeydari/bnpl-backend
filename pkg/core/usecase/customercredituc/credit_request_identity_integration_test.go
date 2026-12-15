//go:build development && integration

package customercredituc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLCreditRequest_RevalidateBlockingDormantAccount(t *testing.T) {
	t.Run("revoked while dormant", func(t *testing.T) {
		testBlockingCreditRequest(t, false)
	})
	t.Run("policy wakes the dormant request during identity lookup", func(t *testing.T) {
		testBlockingCreditRequest(t, true)
	})
}

func testBlockingCreditRequest(t *testing.T, racePolicyWake bool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	pool := newCreditRequestTestPool(t, ctx)
	now := time.Now().UTC().Truncate(time.Microsecond)
	clock := adapterclock.NewFixed(now, time.UTC)
	const code = "0012345678"
	const kind = model.PayInInstallmentsCreditKind

	a, b := model.SubjectID(uuid.New()), model.SubjectID(uuid.New())
	ca, cb := model.ExternalCustomerID(uuid.New()), model.ExternalCustomerID(uuid.New())
	read := func(id model.CreditRequestID) model.CreditRequest {
		t.Helper()

		var out model.CreditRequest
		err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := creditallocationrp.New().Tx(tx)
				var getErr error
				out, getErr = q.GetRequest(ctx, id, false)
				return getErr
			})
		})
		require.NoError(t, err)
		return out
	}

	owners := creditownerrp.New()
	gate, err := purchasegate.New(owners)
	require.NoError(t, err)
	var (
		aID                   model.CreditRequestID
		revoked, outage, wake bool
	)
	resolver := requestTestResolver(func(_ context.Context, in extcustomer.ResolveBySubjectInput) (extcustomer.ResolveBySubjectOutput, error) {
		if in.SubjectID == b.AsExternalSubjectID() {
			return extcustomer.ResolveBySubjectOutput{ExternalCustomerID: cb, Status: extcustomer.ActiveStatus, NationalCode: new(code)}, nil
		}

		require.Equal(t, a.AsExternalSubjectID(), in.SubjectID)
		if !aID.IsZero() {
			leased := read(aID)
			require.Equal(t, model.ProcessingCreditRequestStatus, leased.Status)
			require.NotNil(t, leased.LeaseToken, "identity check must follow a committed lease")
		}

		if wake {
			entry := uuid.New()
			_, insertErr := pool.Exec(
				ctx,
				"INSERT INTO credit_eligibility_entries(id,national_code,created_at,created_by) VALUES($1,$2,$3,'test')",
				entry,
				code,
				now,
			)
			require.NoError(t, insertErr)
			err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					q := creditallocationrp.New().Tx(tx)
					return q.QueueEligibility(
						ctx,
						&entry,
						nil,
						nil,
						nil,
						now,
					)
				})
			})
			require.NoError(t, err)
			wake = false
		}

		switch {
		case revoked:
			return extcustomer.ResolveBySubjectOutput{ExternalCustomerID: ca, Status: extcustomer.ActiveStatus}, nil

		case outage:
			return extcustomer.ResolveBySubjectOutput{}, cerr.ServiceUnavailable(errors.New("synthetic transport outage"))

		default:
			return extcustomer.ResolveBySubjectOutput{ExternalCustomerID: ca, Status: extcustomer.ActiveStatus, NationalCode: new(code)}, nil
		}
	})
	uc := UseCase{
		pool: pool, clock: &clock, creditAllocation: creditallocationrp.New(),
		creditOwners: owners, customerProfile: customerprofilerp.New(), sharedCredit: creditaccountrp.NewSharedCredit(),
		observer: enrollmentDecisionObserver{}, purchaseGate: gate, customerResolver: resolver,
	}
	submit := func(subject model.SubjectID) AssignInitialLimitOutput {
		t.Helper()

		out, err := uc.AssignInitialLimit(ctx, AssignInitialLimitInput{SubjectID: subject, CreditKind: kind})
		require.NoError(t, err)
		return out
	}

	first := submit(a)
	require.True(t, first.RequestCreated)
	require.NotNil(t, first.CreditRequest)
	aID = first.CreditRequest.ID
	original := read(aID)
	require.Nil(t, original.QueueSource)

	for _, temporaryOutage := range []bool{false, true} {
		outage = temporaryOutage
		out := submit(b)
		require.Equal(t, AssignInitialLimitResultPending, out.Result)
		require.False(t, out.RequestCreated)
		require.Nil(t, out.CreditRequest)
		saved := read(aID)
		require.Equal(t, model.PendingCreditRequestStatus, saved.Status)
		require.Nil(t, saved.QueueSource, "identity check must not wake ordinary allocation")
		require.Nil(t, saved.NextAttemptAt)
		require.Nil(t, saved.LeaseToken)
		require.Equal(t, original.AttemptCount, saved.AttemptCount)
	}

	var second AssignInitialLimitOutput
	if racePolicyWake {
		// A policy wake during the Subject RPC must not be lost on restore.
		outage, wake = false, true
		require.False(t, submit(b).RequestCreated)
		queued := read(aID)
		require.NotNil(t, queued.QueueSource)
		require.NotNil(t, queued.NextAttemptAt)
		require.Equal(t, model.PendingCreditRequestStatus, queued.Status)

		// A temporary Customer failure in the allocation queue retains a future
		// retry, then authoritative absence closes A without judgment or grant.
		outage = true
		require.NoError(t, uc.ProcessDueCreditRequests(ctx, 10))
		queued = read(aID)
		require.Equal(t, model.PendingCreditRequestStatus, queued.Status)
		require.NotNil(t, queued.NextAttemptAt)
		require.True(t, queued.NextAttemptAt.After(now))

		outage, revoked = false, true
		clock.Time = *queued.NextAttemptAt
		require.NoError(t, uc.ProcessDueCreditRequests(ctx, 10))
		second = submit(b)
	} else {
		outage, revoked = false, true
		second = submit(b)
	}

	closed := read(aID)
	require.Equal(t, model.CanceledCreditRequestStatus, closed.Status)
	require.Equal(t, model.CreditRequestIdentityEvidenceMissingReason, closed.ReasonCode)
	require.Nil(t, closed.DecisionID)
	require.Equal(t, original.CustomerID, closed.CustomerID)

	require.True(t, second.RequestCreated)
	current := read(second.CreditRequest.ID)
	require.NotEqual(t, aID, current.ID)
	require.Equal(t, original.CreditOwnerID, current.CreditOwnerID)
	require.NotEqual(t, original.CustomerID, current.CustomerID)
	require.Equal(t, cb, current.ExternalCustomerID)
}
