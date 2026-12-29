//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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

func TestGovernedPointPolicyPrecedencePostgres(t *testing.T) {
	f := newPolicyFixture(t)
	addProfile := func() (model.MerchantProfileID, model.ExternalMerchantID) {
		profile := model.MerchantProfileID(uuid.New())
		external := model.ExternalMerchantID(uuid.New())
		_, err := f.pool.Pool.Exec(f.ctx, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
		 VALUES($1,$2,'test','pending_review','high',0,'IR')`, profile, external)
		require.NoError(t, err)

		return profile, external
	}
	profile, external := addProfile()
	other, otherExternal := addProfile()
	addPoint := func(profile model.MerchantProfileID, external model.ExternalMerchantID, kind model.SalesChannelKind) model.MerchantAcceptancePoint {
		id := model.MerchantAcceptancePointID(uuid.New())
		_, err := f.pool.Pool.Exec(
			f.ctx,
			`INSERT INTO merchant_acceptance_points(id,merchant_profile_id,external_merchant_id,external_sales_channel_id,
			 sales_channel_kind,sales_channel_status,reference_version,destination_revision,observed_at)
			 VALUES($1,$2,$3,$4,$5,'active','version','destination',now())`,
			id,
			profile,
			external,
			uuid.NewString(),
			kind,
		)
		require.NoError(t, err)

		return model.MerchantAcceptancePoint{ID: id, MerchantProfileID: profile, SalesChannel: model.SalesChannelSnapshot{Kind: kind}}
	}
	a, b := addPoint(profile, external, model.SocialMediaSalesChannel), addPoint(profile, external, model.SocialMediaSalesChannel)
	c := addPoint(other, otherExternal, model.SocialMediaSalesChannel)
	d := addPoint(other, otherExternal, model.WebsiteSalesChannel)
	provisioningID, provisioning := f.newPublished(t, merchantprovisioningv1.FamilyCode, `{"max_amount_minor":5000000,"max_tenure_months":12,"enable_installments":true,"enable_monthly":false}`)
	f.mustActivate(t, provisioning, "global", "*", 1)
	_, standard := f.newPublished(t, merchantcommission.FamilyCode, `{"default_rate_bps":99,"channel_rates":{},"currency":"IRR"}`)
	commissionID, special := f.newPublished(t, merchantcommission.FamilyCode, `{"default_rate_bps":123,"channel_rates":{},"currency":"IRR"}`)
	settlementID, settlement := f.newPublished(t, merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`)
	f.mustActivate(t, standard, "global", "*", 1)
	f.mustActivate(t, special, dynamicpolicy.AcceptancePointScope, a.ID.String(), 1)
	f.mustActivate(t, settlement, dynamicpolicy.AcceptancePointScope, a.ID.String(), 1)

	read := func(point model.MerchantAcceptancePoint, planCode, commissionScope, settlementScope string) (terms model.PointFinancialTerms, err error) {
		err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var evidence []policymanagementuc.EvidenceInput
				terms, evidence, err = f.runtime.CurrentPointFinancialTerms(ctx, tx, point, planCode)
				if err != nil {
					return err
				}

				require.Len(t, evidence, 3)
				require.Equal(t, "global", evidence[0].Selection.Selected[0].Scope)
				require.Len(t, evidence[1].Selection.Selected, 1)
				require.Len(t, evidence[2].Selection.Selected, 1)
				require.Equal(t, commissionScope, evidence[1].Selection.Selected[0].Scope)
				require.Equal(t, settlementScope, evidence[2].Selection.Selected[0].Scope)
				require.Equal(t, point.ID.String(), evidence[1].Facts["acceptance_point_id"])
				require.Equal(t, planCode, evidence[2].Facts["financing_plan_code"])
				return nil
			})
		})
		return terms, err
	}

	terms, err := read(a, "test_plan", dynamicpolicy.AcceptancePointScope, dynamicpolicy.AcceptancePointScope)
	require.NoError(t, err)
	require.EqualValues(t, 5000000, terms.PurchaseLimits.MaxPurchaseAmountMinor)
	require.EqualValues(t, 12, terms.PurchaseLimits.MaxRepaymentTenureMonths)
	require.Equal(t, provisioningID.String(), terms.PurchaseLimits.ProvisioningPolicy.ID)
	require.Equal(t, model.RateBPS(123), terms.CommissionBPS)
	require.Equal(t, commissionID.String(), terms.CommissionPolicy.ID)
	require.Equal(t, settlementID.String(), terms.SettlementPolicy.ID)

	_, err = read(b, "test_plan", "global", "global")
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)

	_, defaultSettlement := f.newPublished(t, merchantsettlement.FamilyCode,
		`{"installments":[{"month_offset":2,"day_of_month":7,"share_bps":10000}],"business_day_adjustment":"none"}`)
	f.mustActivate(t, defaultSettlement, "global", "*", 1)
	terms, err = read(b, "test_plan", "global", "global")
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(99), terms.CommissionBPS)

	_, social := f.newPublished(t, merchantcommission.FamilyCode, `{"default_rate_bps":111,"channel_rates":{},"currency":"IRR"}`)
	f.mustActivate(t, social, dynamicpolicy.SalesChannelTypeScope, string(model.SocialMediaSalesChannel), 1)
	terms, err = read(b, "test_plan", dynamicpolicy.SalesChannelTypeScope, "global")
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(111), terms.CommissionBPS)

	_, merchant := f.newPublished(t, merchantcommission.FamilyCode, `{"default_rate_bps":120,"channel_rates":{},"currency":"IRR"}`)
	f.mustActivate(t, merchant, "merchant_profile", profile.String(), 1)
	terms, err = read(b, "test_plan", "merchant_profile", "global")
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(120), terms.CommissionBPS)
	terms, err = read(a, "test_plan", dynamicpolicy.AcceptancePointScope, dynamicpolicy.AcceptancePointScope)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(123), terms.CommissionBPS)

	terms, err = read(c, "test_plan", dynamicpolicy.SalesChannelTypeScope, "global")
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(111), terms.CommissionBPS)
	terms, err = read(d, "test_plan", "global", "global")
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(99), terms.CommissionBPS)

	// The Plan code is an actual governed condition inside the same Scope.
	// A higher-priority plan-specific rule cannot affect the sibling plan.
	publishConditional := func(family, configuration string) uuid.UUID {
		policyID, versionID, maker := uuid.New(), uuid.New(), uuid.New()
		_, err := f.uc.CreatePolicy(f.ctx, policymanagementuc.DefinitionInput{
			ID: policyID, Family: family, Code: "p_" + strings.ReplaceAll(policyID.String(), "-", "")[:16], Name: "plan-specific policy",
		}, maker)
		require.NoError(t, err)
		_, err = f.uc.CreateVersion(f.ctx, policyID, policymanagementuc.VersionInput{
			ID: versionID, Version: 1, Configuration: json.RawMessage(configuration),
			Conditions: json.RawMessage(`{"field":"financing_plan_code","operator":"eq","value":"second_plan"}`),
		}, maker)
		require.NoError(t, err)
		f.publish(t, policyID, versionID, 1, uuid.New())

		return versionID
	}
	planCommission := publishConditional(merchantcommission.FamilyCode, `{"default_rate_bps":234,"channel_rates":{},"currency":"IRR"}`)
	planSettlement := publishConditional(merchantsettlement.FamilyCode, `{"installments":[{"month_offset":3,"day_of_month":9,"share_bps":10000}],"business_day_adjustment":"none"}`)
	f.mustActivate(t, planCommission, dynamicpolicy.AcceptancePointScope, a.ID.String(), 2)
	f.mustActivate(t, planSettlement, dynamicpolicy.AcceptancePointScope, a.ID.String(), 2)
	first, err := read(a, "test_plan", dynamicpolicy.AcceptancePointScope, dynamicpolicy.AcceptancePointScope)
	require.NoError(t, err)
	second, err := read(a, "second_plan", dynamicpolicy.AcceptancePointScope, dynamicpolicy.AcceptancePointScope)
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(123), first.CommissionBPS)
	require.Equal(t, model.RateBPS(234), second.CommissionBPS)
	require.NotEqual(t, first.SettlementSchedule, second.SettlementSchedule)
	// Both plans are independently selected from the same transaction-local
	// candidate partitions. Evidence must identify the exact plan facts, not
	// merely reuse the first evaluation result.
	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			reader := f.runtime.ForPointRead(tx)
			for _, item := range []struct {
				code string
				want model.PointFinancialTerms
			}{{"test_plan", first}, {"second_plan", second}, {"test_plan", first}} {
				actual, evidence, err := reader.CurrentPointFinancialTerms(ctx, tx, a, item.code)
				require.NoError(t, err)
				require.Equal(t, item.want, actual)
				require.Len(t, evidence, 3)
				require.Equal(t, item.code, evidence[1].Facts["financing_plan_code"])
				require.Equal(t, item.code, evidence[2].Facts["financing_plan_code"])
			}
			_, _, err := reader.CurrentPointFinancialTerms(ctx, tx, b, "test_plan")
			require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)
			return nil
		})
	})
	require.NoError(t, err)
	// A future candidate is loaded with the partition. Crossing its inclusive
	// start and exclusive end must change the selected rule without a new DB
	// round trip or carrying a stale financial authorization across requests.
	future := publishConditional(merchantcommission.FamilyCode, `{"default_rate_bps":345,"channel_rates":{},"currency":"IRR"}`)
	start := f.clock.Now().Add(time.Second)
	end := start.Add(time.Second)
	_, err = f.uc.Activate(f.ctx, policymanagementuc.AssignmentInput{
		ID: uuid.New(), Scope: dynamicpolicy.AcceptancePointScope,
		SubjectID: a.ID.String(), VersionID: future, Priority: 3,
		ValidFrom: start, ValidUntil: &end, Reason: "test exact policy validity boundary",
	}, uuid.New())
	require.NoError(t, err)
	err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			reader := f.runtime.ForPointRead(tx)
			for i, want := range []model.RateBPS{234, 345, 234} {
				if i > 0 {
					f.clock.Advance(time.Second)
				}
				actual, evidence, err := reader.CurrentPointFinancialTerms(ctx, tx, a, "second_plan")
				require.NoError(t, err)
				require.Equal(t, want, actual.CommissionBPS)
				require.Equal(t, f.clock.Now(), evidence[1].Selection.EvaluatedAt)
			}
			return nil
		})
	})
	require.NoError(t, err)
	terms, err = read(b, "second_plan", "merchant_profile", "global")
	require.NoError(t, err)
	require.Equal(t, model.RateBPS(120), terms.CommissionBPS)
	_, err = f.activate(planCommission, dynamicpolicy.AcceptancePointScope, a.ID.String(), 2, uuid.New())
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	_, err = f.activate(social, dynamicpolicy.SalesChannelTypeScope, uuid.NewString(), 1, uuid.New())
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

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
			require.Equal(t, model.RateBPS(120), eval.RateBPS)
			return nil
		})
	})
	require.NoError(t, err)
}
