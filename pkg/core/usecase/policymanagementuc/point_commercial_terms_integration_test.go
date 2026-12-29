//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestExactPointPolicySelectionPostgres(t *testing.T) {
	f := newPolicyFixture(t)
	profile := model.MerchantProfileID(uuid.New())
	external := model.ExternalMerchantID(uuid.New())
	_, err := f.pool.Pool.Exec(
		f.ctx,
		`INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
		 VALUES($1,$2,'test','pending_review','high',0,'IR')`,
		profile,
		external,
	)
	require.NoError(t, err)

	addPoint := func() model.MerchantAcceptancePoint {
		id := model.MerchantAcceptancePointID(uuid.New())
		_, err := f.pool.Pool.Exec(
			f.ctx,
			`INSERT INTO merchant_acceptance_points(id,merchant_profile_id,external_merchant_id,external_sales_channel_id,
			 sales_channel_kind,sales_channel_status,reference_version,destination_revision,observed_at)
			 VALUES($1,$2,$3,$4,'social_media','active','version','destination',now())`,
			id,
			profile,
			external,
			uuid.NewString(),
		)
		require.NoError(t, err)

		return model.MerchantAcceptancePoint{ID: id, MerchantProfileID: profile}
	}
	a, b := addPoint(), addPoint()
	provisioningID, provisioning := f.newPublished(t, merchantprovisioningv1.FamilyCode, `{"max_amount_minor":5000000,"max_tenure_months":12,"enable_installments":true,"enable_monthly":false}`)
	f.mustActivate(t, provisioning, "global", "*", 1)
	_, standard := f.newPublished(t, merchantcommission.FamilyCode, `{"default_rate_bps":99,"channel_rates":{},"currency":"IRR"}`)
	commissionID, special := f.newPublished(t, merchantcommission.FamilyCode, `{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`)
	settlementID, settlement := f.newPublished(t, merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`)
	f.mustActivate(t, standard, "global", "*", 1)
	f.mustActivate(t, special, dynamicpolicy.AcceptancePointScope, a.ID.String(), 1)
	f.mustActivate(t, settlement, dynamicpolicy.AcceptancePointScope, a.ID.String(), 1)

	read := func(point model.MerchantAcceptancePoint) (terms model.PointFinancialTerms, err error) {
		err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var evidence []policymanagementuc.EvidenceInput
				terms, evidence, err = f.runtime.CurrentPointFinancialTerms(ctx, tx, point, "test_plan")
				if err != nil {
					return err
				}

				require.Len(t, evidence, 3)
				require.Equal(t, "global", evidence[0].Selection.Selected[0].Scope)
				for _, selection := range evidence[1:] {
					require.Len(t, selection.Selection.Selected, 1)
					require.Equal(t, point.ID.String(), selection.Selection.Selected[0].SubjectID)
				}
				return nil
			})
		})
		return terms, err
	}

	terms, err := read(a)
	require.NoError(t, err)
	require.EqualValues(t, 5000000, terms.PurchaseLimits.MaxPurchaseAmountMinor)
	require.EqualValues(t, 12, terms.PurchaseLimits.MaxRepaymentTenureMonths)
	require.Equal(t, provisioningID.String(), terms.PurchaseLimits.ProvisioningPolicy.ID)
	require.Equal(t, model.RateBPS(123), terms.CommissionBPS)
	require.Equal(t, commissionID.String(), terms.CommissionPolicy.ID)
	require.Equal(t, settlementID.String(), terms.SettlementPolicy.ID)

	_, err = read(b)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)

	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			resolved, _, err := f.runtime.CurrentMerchantCommission(ctx, tx, policymanagementuc.MerchantCommissionQuery{
				MerchantProfileID: profile,
				PurchaseChannel:   model.PaymentLinkPurchaseChannel,
				FinancingPlanCode: "test_plan",
			})
			require.NoError(t, err)
			eval, err := resolved.Evaluate(model.PaymentLinkPurchaseChannel)
			require.NoError(t, err)
			require.Equal(t, model.RateBPS(99), eval.RateBPS)
			return nil
		})
	})
	require.NoError(t, err)
}
