//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPostgreSQLSettlement_PointTerminationDoesNotInterruptPOSReconciliation(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "point-history", f.client)

	pointID := uuid.New()
	f.exec(t, `INSERT INTO merchant_acceptance_points (
		id, merchant_profile_id, external_merchant_id, external_sales_channel_id,
		sales_channel_kind, sales_channel_status, reference_version, destination_revision, observed_at
	) SELECT $1,id,external_merchant_id,'history-channel','social_media','active','1','destination-1',$3
	FROM merchant_profiles WHERE id=$2`, pointID, f.merchant, f.activatedAt)

	contract := f.contract(t)
	f.activate(t, uc, contract)
	originalPlan := f.plan(t, contract.ID)
	due := f.installments(t, contract.ID)[0].DueAt

	f.clock.Set(due.Add(time.Hour))
	f.client.executeErrs = []error{cerr.ServiceUnavailable(context.DeadlineExceeded)}
	dispatched, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, dispatched.Unresolved)
	sent := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, sent.Status)
	require.NotNil(t, sent.DispatchMerchantID)
	require.NotNil(t, sent.DispatchEntitlementID)
	require.Equal(t, contract.FinancialMerchantEntitlementID.String(), *sent.DispatchEntitlementID)
	require.NotNil(t, sent.NextReconcileAt)

	f.exec(t, `WITH decision AS (
        INSERT INTO decisions(type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,actor_id,decided_at,created_at)
        VALUES ('membership','merchant_acceptance_point',$1,'approved',ARRAY['POINT_TERMINATED'],'merchant-acceptance-point-lifecycle','1','IR','admin',$3,$5,$5)
        RETURNING id
    ) INSERT INTO merchant_acceptance_point_lifecycle (
		acceptance_point_id, merchant_profile_id, revision, from_status, to_status,
		actor_subject_id, command_id, occurred_at, actor_type, actor_tenant_id, actor_context_id,
        decision_id, reason_code, public_reason, internal_note
	) SELECT $1,$2,1,'pending_readiness','terminated',$3,$4,$5,'admin',gen_random_uuid(),gen_random_uuid(),
        decision.id,'POINT_TERMINATED','isolated historical settlement exercise','' FROM decision`,
		pointID, f.merchant, uuid.New(), uuid.New(), f.clock.Now())

	f.clock.Set(sent.NextReconcileAt.Add(time.Second))
	f.client.succeed(t, sent, f.clock.Now())
	reconciled, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, reconciled.Succeeded)
	require.Equal(t, []string{sent.IdempotencyKey}, f.client.executeKeys())

	settled := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, settled.Status)
	require.Equal(t, sent.ID, settled.ID)
	require.Equal(t, sent.AmountMinor, settled.AmountMinor)
	require.Equal(t, sent.DispatchMerchantID, settled.DispatchMerchantID)
	require.Equal(t, sent.DispatchEntitlementID, settled.DispatchEntitlementID)

	completed := f.plan(t, contract.ID)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, completed.Status)
	require.Equal(t, originalPlan.ID, completed.ID)
	require.Equal(t, originalPlan.PolicyID, completed.PolicyID)
	require.Equal(t, originalPlan.PolicyVersion, completed.PolicyVersion)
	require.Equal(t, originalPlan.NetSettlementAmountMinor, completed.NetSettlementAmountMinor)
}
