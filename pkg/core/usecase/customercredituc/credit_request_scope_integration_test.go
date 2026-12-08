//go:build development && integration

package customercredituc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type requestTestResolver func(context.Context, extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error)

func (f requestTestResolver) ResolveByMobile(ctx context.Context, in extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
	return f(ctx, in)
}

type requestTestGuarantee struct {
	purchasegate.AllowOrganizationalGuarantee
	failure error
}

func (g requestTestGuarantee) AssertForLimit(context.Context, repo.Tx, model.CreditOwnerID, model.Currency, model.CreditAccountID, uint64, time.Time) error {
	return g.failure
}

// seedCreditRequestTestInitialPolicy supplies a real published policy, so the
// grant writes the same managed decision provenance as production.
func seedCreditRequestTestInitialPolicy(t *testing.T, ctx context.Context, pool *postgres.Pool, now time.Time) {
	t.Helper()

	_, err := pool.Exec(ctx, `WITH ids AS (SELECT gen_random_uuid() AS id, gen_random_uuid() AS actor),
p AS (
  INSERT INTO policies(id,family,code,name,created_by,created_at)
  SELECT id,$1,'credit_request_fixture','Test initial credit',actor,$2 FROM ids RETURNING id,created_by
), v AS (
  INSERT INTO policy_versions(id,policy_id,version,revision,schema_version,evaluator_version,configuration,created_by,created_at,updated_at,updated_by,published_at,published_by)
  SELECT id,id,1,2,1,'v1','{"default_amount_minor":100000000,"max_amount_minor":2000000000,"valid_days":365}'::jsonb,created_by,$2,$2,created_by,$2,created_by FROM p RETURNING id,created_by
), a AS (
  INSERT INTO policy_assignments(managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,valid_from,created_by,created_at,updated_at)
  SELECT id,$1,id::text,'1','global','*',$2,created_by::text,$2,$2 FROM v RETURNING policy_family
)
INSERT INTO policy_family_revisions(family,revision)
SELECT policy_family,1 FROM a
ON CONFLICT(family) DO UPDATE SET revision=policy_family_revisions.revision+1`, initialcreditlimit.FamilyCode, now)
	require.NoError(t, err)
}

func newCreditRequestTestPool(t *testing.T, ctx context.Context) *postgres.Pool {
	t.Helper()
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn)
	schema := "request_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.MaxConns = 3
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, cleanupErr := pool.Exec(context.WithoutCancel(ctx), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		if cleanupErr != nil {
			t.Errorf("drop request scope test schema: %v", cleanupErr)
		}

		_ = pool.Close()
	})

	ddl, err := os.ReadFile("../../../adapter/db/postgres/migrationsrp/000_schema.sql")
	require.NoError(t, err)
	baseline := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	baseline = strings.NewReplacer(
		"SET search_path TO bnpl;",
		"SET search_path TO "+schema+";",
		"bnpl.",
		schema+".",
		"pg_catalog, bnpl",
		"pg_catalog, "+schema,
		"SET search_path = bnpl, pg_temp",
		"SET search_path = "+schema+", pg_temp",
	).Replace(baseline)
	_, err = pool.Exec(ctx, baseline)
	require.NoError(t, err)
	return pool
}

func TestPostgreSQLCreditRequest_ClaimScopeTransitionLeaseAndTermination(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	pool := newCreditRequestTestPool(t, ctx)
	now := time.Now().UTC().Truncate(time.Microsecond)
	owner := model.CreditOwnerID(uuid.New())
	customer := model.CustomerID(uuid.New())
	external := model.ExternalCustomerID(uuid.New())
	partner := uuid.New()
	membership := model.BusinessPartnerMembershipID(uuid.New())
	const identity = "0012345678"
	const phone = "+989121234567"
	ownerStore := creditownerrp.New()
	requestStore := creditallocationrp.New()
	identityRepo := customerprofilerp.New()
	decisions := decisionrp.New()
	run := func(do func(context.Context, repo.Tx) error) error {
		return pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error { return c.Tx(ctx, do) })
	}
	_, err := pool.Exec(ctx, "INSERT INTO credit_owners(id,national_code) VALUES($1,$2)", owner.UUID(), identity)
	require.NoError(t, err)
	_, err = pool.Exec(
		ctx,
		"INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status) VALUES($1,$2,$3,$4,'IR','active')",
		customer.UUID(),
		uuid.New(),
		external.UUID(),
		owner.UUID(),
	)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "INSERT INTO business_partners(id,external_organization_id,display_name,status) VALUES($1,$2,'test partner','active')", partner, uuid.New())
	require.NoError(t, err)
	decision := func(ctx context.Context, tx repo.Tx, dt model.DecisionType, tt model.DecisionTargetType, id uuid.UUID, outcome model.DecisionOutcome, reason string, prior *model.DecisionID) (model.Decision, error) {
		actor := uuid.New()
		return decisions.Tx(tx).Create(
			ctx,
			dt,
			tt,
			id,
			outcome,
			[]string{reason},
			"business-partner-membership",
			"v1",
			model.IRJurisdiction,
			model.AdminDecisionActorType,
			&actor,
			prior,
			nil,
			nil,
			now,
			now,
			"",
			"",
		)
	}
	insert := func() model.CreditRequest {
		var r model.CreditRequest
		require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
			state, err := ownerStore.Tx(tx).LockCreditState(ctx, owner)
			if err != nil {
				return err
			}

			scope, generation, membershipID := state.CreditRequestScope()
			queue := model.NewCreditRequestQueueSource
			r, err = requestStore.Tx(tx).InsertRequest(ctx, model.CreditRequest{
				CreditOwnerID: owner, Scope: scope, ScopeGeneration: generation, MembershipID: membershipID,
				CustomerID: customer, ExternalCustomerID: external, NationalCode: identity, MobileE164: phone,
				CreditKind: model.PayInInstallmentsCreditKind, Currency: model.IRRCurrency,
				RequestedAt: now, QueueSource: &queue, NextAttemptAt: &now,
			})
			return err
		}))
		return r
	}
	read := func(id model.CreditRequestID) model.CreditRequest {
		var out model.CreditRequest
		require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
			var err error
			out, err = requestStore.Tx(tx).GetRequest(ctx, id, false)
			return err
		}))
		return out
	}
	runtimeClock := now
	registry, err := dynamicpolicy.NewRegistry(initialcreditlimit.Family())
	require.NoError(t, err)
	runtime, err := policymanagementuc.NewRuntime(
		managedpolicyrp.New(),
		registry,
		adapterclock.NewFixed(now, time.UTC),
		checkoutdecisionallocationrp.New(),
		financingplanrp.New(),
	)
	require.NoError(t, err)
	uc := UseCase{
		pool: pool, creditAllocation: requestStore, creditOwners: ownerStore, customerProfile: identityRepo,
		clock: adapterclock.NewFixed(now, time.UTC), managedRuntime: runtime,
	}
	orig := insert()
	require.Equal(t, int64(1), orig.ScopeGeneration)
	require.Equal(t, model.PersonalCreditScope, orig.Scope)
	require.Nil(t, orig.MembershipID)

	var activation model.Decision
	identityCalls := 0
	uc.customerResolver = requestTestResolver(func(ctx context.Context, input extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
		identityCalls++
		if got := read(orig.ID); got.Status != model.ProcessingCreditRequestStatus || got.LeaseToken == nil {
			return extcustomer.ResolveByMobileOutput{}, fmt.Errorf("worker called identity without a committed claim")
		}

		if err := run(func(ctx context.Context, tx repo.Tx) error {
			q := ownerStore.Tx(tx)
			if _, err := q.LockCreditState(ctx, owner); err != nil {
				return err
			}

			eligible, err := decision(
				ctx,
				tx,
				model.EligibilityDecisionType,
				model.CreditOwnerDecisionTargetType,
				owner.UUID(),
				model.ApprovedDecisionOutcome,
				"MEMBERSHIP_ELIGIBILITY_APPROVED",
				nil,
			)
			if err != nil {
				return err
			}

			if _, err = tx.Exec(
				ctx,
				"INSERT INTO business_partner_membership_eligibilities(decision_id,business_partner_id,credit_owner_id) VALUES($1,$2,$3)",
				eligible.ID.UUID(),
				partner,
				owner.UUID(),
			); err != nil {
				return err
			}

			activation, err = decision(
				ctx,
				tx,
				model.CreditScopeDecisionType,
				model.CreditOwnerDecisionTargetType,
				owner.UUID(),
				model.ApprovedDecisionOutcome,
				"CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL",
				&eligible.ID,
			)
			if err != nil {
				return err
			}

			if _, err = tx.Exec(
				ctx,
				"INSERT INTO business_partner_memberships(id,business_partner_id,credit_owner_id,eligibility_decision_id,status,last_decision_id) VALUES($1,$2,$3,$4,'active',$5)",
				membership.UUID(),
				partner,
				owner.UUID(),
				eligible.ID.UUID(),
				activation.ID.UUID(),
			); err != nil {
				return err
			}

			scope := model.OrganizationalCreditScope
			return q.SetCreditScope(ctx, owner, &scope, &membership)
		}); err != nil {
			return extcustomer.ResolveByMobileOutput{}, err
		}

		return extcustomer.ResolveByMobileOutput{ExternalCustomerID: external, NationalCode: identity, Status: extcustomer.ActiveStatus}, nil
	})
	out, err := uc.processCreditRequest(ctx, orig.ID)
	require.NoError(t, err)
	require.NotNil(t, out.CreditRequest)
	require.Equal(t, model.CanceledCreditRequestStatus, out.CreditRequest.Status)
	require.Equal(t, AssignInitialLimitResultCanceled, out.Result)
	require.Equal(t, model.CreditRequestSupersededReason, out.CreditRequest.ReasonCode)
	canceled := read(orig.ID)
	require.Nil(t, canceled.DecisionID)
	require.Nil(t, canceled.QueueSource)
	require.Nil(t, canceled.LeaseToken)
	require.NotNil(t, canceled.CompletedAt)
	_, err = uc.processCreditRequest(ctx, orig.ID)
	require.NoError(t, err)
	require.Equal(t, 1, identityCalls, "late worker retry must not call identity or write capacity again")

	org := insert()
	require.Equal(t, int64(2), org.ScopeGeneration)
	require.Equal(t, &membership, org.MembershipID)
	var firstClaim model.CreditRequest
	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		if _, err := ownerStore.Tx(tx).LockCreditState(ctx, owner); err != nil {
			return err
		}

		var err error
		firstClaim, err = requestStore.Tx(tx).ClaimRequest(ctx, org.ID, now, now.Add(creditRequestLease))
		return err
	}))
	require.Equal(t, 1, firstClaim.AttemptCount)
	now = now.Add(3 * time.Minute)
	uc.clock = adapterclock.NewFixed(now, time.UTC)
	uc.customerResolver = requestTestResolver(func(context.Context, extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
		return extcustomer.ResolveByMobileOutput{}, cerr.ExternalServiceUnavailable(fmt.Errorf("fixture dependency temporarily unavailable"))
	})
	out, err = uc.processCreditRequest(ctx, org.ID)
	require.NoError(t, err)
	require.Equal(t, model.PendingCreditRequestStatus, out.CreditRequest.Status)
	require.Equal(t, "", out.CreditRequest.ReasonCode)
	retry := read(org.ID)
	require.Equal(t, 2, retry.AttemptCount)
	require.True(t, retry.NextAttemptAt.After(now))
	require.Nil(t, retry.DecisionID)

	// Suspension is temporary inside this same organizational generation.
	var suspension, reactivate model.Decision
	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		if _, err := ownerStore.Tx(tx).LockCreditState(ctx, owner); err != nil {
			return err
		}

		var err error
		suspension, err = decision(
			ctx,
			tx,
			model.RestrictionDecisionType,
			model.BusinessPartnerMembershipDecisionTargetType,
			membership.UUID(),
			model.RestrictedDecisionOutcome,
			"MEMBERSHIP_SUSPENDED",
			&activation.ID,
		)
		if err != nil {
			return err
		}

		_, err = tx.Exec(
			ctx,
			"UPDATE business_partner_memberships SET status='suspended',suspended_at=$2,updated_at=$2,last_decision_id=$3 WHERE id=$1",
			membership.UUID(),
			now,
			suspension.ID.UUID(),
		)
		return err
	}))
	now = retry.NextAttemptAt.Add(time.Second)
	uc.clock = adapterclock.NewFixed(now, time.UTC)
	suspendedIdentityCalls := 0
	uc.customerResolver = requestTestResolver(func(context.Context, extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
		suspendedIdentityCalls++
		return extcustomer.ResolveByMobileOutput{}, fmt.Errorf("suspended request must not call identity")
	})
	out, err = uc.processCreditRequest(ctx, org.ID)
	require.NoError(t, err)
	require.Equal(t, 0, suspendedIdentityCalls)
	require.Equal(t, model.PendingCreditRequestStatus, out.CreditRequest.Status)
	paused := read(org.ID)
	require.Equal(t, retry.ScopeGeneration, paused.ScopeGeneration)
	require.Equal(t, model.CreditRequestMembershipRestrictedReason, paused.ReasonCode)
	require.True(t, paused.NextAttemptAt.After(now))

	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		if _, err := ownerStore.Tx(tx).LockCreditState(ctx, owner); err != nil {
			return err
		}

		var err error
		reactivate, err = decision(
			ctx,
			tx,
			model.RestrictionDecisionType,
			model.BusinessPartnerMembershipDecisionTargetType,
			membership.UUID(),
			model.UnrestrictedDecisionOutcome,
			"MEMBERSHIP_REACTIVATED",
			&suspension.ID,
		)
		if err != nil {
			return err
		}

		_, err = tx.Exec(
			ctx,
			"UPDATE business_partner_memberships SET status='active',suspended_at=NULL,updated_at=$2,last_decision_id=$3 WHERE id=$1",
			membership.UUID(),
			now,
			reactivate.ID.UUID(),
		)
		return err
	}))
	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		state, err := ownerStore.Tx(tx).LockCreditState(ctx, owner)
		if err == nil && !paused.IsInScope(state) {
			return fmt.Errorf("reactivation unexpectedly superseded the existing request")
		}

		return err
	}))

	// Run real request finalization with deterministic (non-network) policy
	// and guarantee ports. Temporary guarantees can replenish; they are not
	// decisions against the person. A configured explicit denial is different.
	entryID := uuid.New()
	_, err = pool.Exec(
		ctx,
		"INSERT INTO credit_eligibility_entries(id,national_code,credit_owner_id,created_by,created_at) VALUES($1,$2,$3,'test',$4)",
		entryID,
		identity,
		owner.UUID(),
		now,
	)
	require.NoError(t, err)
	putRule := func(strategy model.CreditAllocationStrategy, version int64, limit uint64) model.CreditAllocationRule {
		var rule model.CreditAllocationRule
		require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
			var err error
			rule, err = requestStore.Tx(tx).PutRule(ctx, model.CreditAllocationRule{
				Scope: model.IndividualCreditAllocationScope, EligibilityID: &entryID,
				CreditKind: model.PayInInstallmentsCreditKind, Currency: model.IRRCurrency,
				Strategy: strategy, FixedAmountMinor: limit, Version: version, CreatedAt: now, CreatedBy: "test",
			})
			return err
		}))
		return rule
	}
	putRule(model.FixedLimitCreditAllocationStrategy, 1, 1000)
	uc.sharedCredit = creditaccountrp.NewSharedCredit()
	uc.creditAccount = creditaccountrp.New()
	uc.purchaseGate, err = purchasegate.New(ownerStore)
	require.NoError(t, err)
	uc.customerResolver = requestTestResolver(func(context.Context, extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
		return extcustomer.ResolveByMobileOutput{ExternalCustomerID: external, NationalCode: identity, Status: extcustomer.ActiveStatus}, nil
	})
	tests := []struct {
		name, reason     string
		configurePolicy  bool
		guaranteeFailure error
	}{
		{name: "missing initial policy", reason: model.CreditRequestPolicyUnconfiguredReason},
		{name: "missing guarantee", reason: model.CreditRequestGuaranteeMissingReason, configurePolicy: true, guaranteeFailure: purchasegate.ErrGuaranteeRequired},
		{name: "replenishable capacity", reason: model.CreditRequestCapacityUnavailableReason, guaranteeFailure: purchasegate.ErrGuaranteeCapacityExceeded},
		{name: "technical failure", reason: model.CreditRequestTechnicalRetryReason, guaranteeFailure: errors.New("fixture capacity store interrupted")},
	}
	for _, tc := range tests {
		now = read(org.ID).NextAttemptAt.Add(time.Second)
		uc.clock = adapterclock.NewFixed(now, time.UTC)
		if tc.configurePolicy {
			seedCreditRequestTestInitialPolicy(t, ctx, pool, runtimeClock)
		}

		uc.orgGuarantee = requestTestGuarantee{failure: tc.guaranteeFailure}
		_, err = uc.processCreditRequest(ctx, org.ID)
		if tc.reason == model.CreditRequestTechnicalRetryReason {
			require.ErrorIs(t, err, tc.guaranteeFailure, tc.name)
		} else {
			require.NoError(t, err, tc.name)
		}

		queued := read(org.ID)
		require.Equal(t, model.PendingCreditRequestStatus, queued.Status, tc.name)
		require.Equal(t, tc.reason, queued.ReasonCode, tc.name)
		require.Nil(t, queued.DecisionID, tc.name)
		require.NotNil(t, queued.NextAttemptAt, tc.name)
		require.LessOrEqual(t, queued.NextAttemptAt.Sub(now), creditRequestRetryMax, tc.name)
	}

	rule := putRule(model.DenyCreditAllocationStrategy, 2, 0)
	now = read(org.ID).NextAttemptAt.Add(time.Second)
	uc.clock = adapterclock.NewFixed(now, time.UTC)
	uc.decision, uc.fingerprintHasher = decisions, sha256fingerprint.New()
	out, err = uc.processCreditRequest(ctx, org.ID)
	require.NoError(t, err)
	require.NotNil(t, out.CreditRequest)
	require.Equal(t, model.RejectedCreditRequestStatus, out.CreditRequest.Status)
	require.Equal(t, model.CreditRequestAllocationDeniedReason, out.CreditRequest.ReasonCode)
	require.Equal(t, model.DeniedDecisionOutcome, out.Decision.Outcome)
	require.NotNil(t, read(org.ID).DecisionID)
	var matches int
	require.NoError(t, pool.Pool.QueryRow(ctx, "SELECT count(*) FROM decision_reasons WHERE decision_id=$1 AND rule_code='credit_allocation' AND rule_version='2' AND evidence->>'allocation_rule_id'=$2", out.Decision.ID.UUID(), rule.ID.String()).Scan(&matches))
	require.Equal(t, 1, matches)
	// Termination must preserve terminal history and cancel a still-open request.
	orgPending := insert()

	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		q := ownerStore.Tx(tx)
		if _, err := q.LockCreditState(ctx, owner); err != nil {
			return err
		}

		end, err := decision(
			ctx,
			tx,
			model.MembershipDecisionType,
			model.BusinessPartnerMembershipDecisionTargetType,
			membership.UUID(),
			model.ApprovedDecisionOutcome,
			"MEMBERSHIP_TERMINATED",
			&reactivate.ID,
		)
		if err != nil {
			return err
		}

		if _, err = tx.Exec(
			ctx,
			"UPDATE business_partner_memberships SET status='terminated',terminated_at=$2,updated_at=$2,last_decision_id=$3 WHERE id=$1",
			membership.UUID(),
			now,
			end.ID.UUID(),
		); err != nil {
			return err
		}

		personal := model.PersonalCreditScope
		return q.SetCreditScope(ctx, owner, &personal, nil)
	}))
	require.Equal(t, model.RejectedCreditRequestStatus, read(org.ID).Status)
	require.Equal(t, model.CanceledCreditRequestStatus, read(orgPending.ID).Status)
	reopened := insert()
	require.Equal(t, int64(3), reopened.ScopeGeneration)
	require.Equal(t, model.PersonalCreditScope, reopened.Scope)
	require.Nil(t, reopened.MembershipID)
	require.Nil(t, reopened.DecisionID)
	require.NotEqual(t, orig.ID, reopened.ID)
}
