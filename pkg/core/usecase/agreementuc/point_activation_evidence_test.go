package agreementuc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestLockPointActivationEvidenceDoesNotRequireCheckout(t *testing.T) {
	for _, name := range []string{"exact evidence", "wrong merchant", "revoked grant", "missing consent", "current link evidence", "changed activation policy"} {
		t.Run(name, func(t *testing.T) {
			h, legal := pointCheckoutLegalFixture(t)
			ctx := t.Context()
			tx := fakeTx{}
			profileID, pointID := legal.Source.MerchantProfileID, legal.Source.AcceptancePointID
			scope := model.MerchantPointPaymentLinkScope{
				MerchantProfileID: profileID, AcceptancePointID: pointID, ExternalMerchantID: fixtureExternalMerchant,
			}
			profiles := mock.NewMerchantProfile(t)
			profileQ := mock.NewMerchantProfileTxQueryer(t)
			h.uc.merchantProfiles = profiles
			owner := fixtureExternalMerchant
			if name == "wrong merchant" {
				owner = model.ExternalMerchantID{77}
			}

			profiles.EXPECT().Tx(tx).Return(profileQ).Once()
			profileQ.EXPECT().LockByID(ctx, profileID).Return(model.MerchantProfile{
				ID: profileID, ExternalMerchantID: owner, Status: model.PendingReviewMerchantStatus,
				CommercialStatus: model.ActiveMerchantCommercialStatus,
			}, nil).Once()
			points := mock.NewMerchantAcceptancePoint(t)
			plans := mock.NewFinancingPlan(t)
			policies := &pointAnnexPoliciesFixture{}
			sources := PointAnnexDraftSources{Points: points, Plans: plans, Policies: policies}

			if name == "wrong merchant" {
				out, err := h.uc.LockPointActivationEvidence(ctx, tx, sources, scope)
				require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
				require.Empty(t, out)
				return
			}

			planID, versionID := model.FinancingPlanID{1}, model.FinancingPlanVersionID{1}
			schedule := model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
				{Sequence: 1, DueKind: model.AtPurchaseFinancingDue},
				{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
			}}
			rawSchedule, err := json.Marshal(schedule)
			require.NoError(t, err)
			policies.terms = model.PointFinancialTerms{
				PurchaseLimits:    model.PointPurchaseLimits{Currency: model.IRRCurrency, MaxPurchaseAmountMinor: 5_000_000_000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"}},
				AcceptancePointID: pointID, Currency: model.IRRCurrency, CommissionBPS: 200,
				CommissionPolicy:   model.AgreementPolicyRef{ID: "point-commission", Version: "1"},
				SettlementPolicy:   model.AgreementPolicyRef{ID: "point-settlement", Version: "1"},
				SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
			}
			snapshot, err := json.Marshal(pointAnnexDraftSnapshot{
				ApprovalRevision: 1,
				MerchantAgreementTerms: model.MerchantAgreementTerms{
					Schema: model.AgreementSnapshotVersion, Currency: model.IRRCurrency,
					Rows: []model.MerchantAgreementCommercialRow{{
						PlanID: planID, PlanVersionID: versionID, PlanVersion: 1, PlanCode: "test_plan",
						PointLimits:      &policies.terms.PurchaseLimits,
						InstallmentCount: 2, InitialPaymentRequired: true, Schedule: schedule,
						Channel: model.PaymentLinkPurchaseChannel, CommissionAtIssueBPS: 200, CommissionMinBPS: 200, CommissionMaxBPS: 200,
						CommissionPolicy: policies.terms.CommissionPolicy, SettlementPolicy: policies.terms.SettlementPolicy,
						SettlementSchedule: policies.terms.SettlementSchedule,
					}},
				},
			})
			require.NoError(t, err)
			annex := h.agreements.agreements[legal.Annex.ID]
			annex.TermsSnapshot = snapshot
			h.agreements.agreements[annex.ID] = annex

			pointQ := mock.NewMerchantAcceptancePointTxQueryer(t)
			points.EXPECT().Tx(tx).Return(pointQ).Once()
			point := model.MerchantAcceptancePoint{
				ID: pointID, MerchantProfileID: profileID, Status: model.PendingReadinessAcceptancePointStatus,
				SalesChannel: model.SalesChannelSnapshot{
					ID: "test-social", ExternalMerchantID: fixtureExternalMerchant, Kind: model.SocialMediaSalesChannel,
					Status: model.ActiveSalesChannel, ReferenceVersion: "1", DestinationRevision: "test-revision", ObservedAt: h.now,
				},
			}
			linkCase := name == "current link evidence" || name == "changed activation policy"
			if linkCase {
				point.Status = model.ActiveAcceptancePointStatus
				point.LifecycleRevision = 1
			}

			pointQ.EXPECT().GetByID(ctx, profileID, pointID).Return(point, nil).Once()
			eligibility := model.PointEligibilityScope{
				MerchantProfileID: profileID, AcceptancePointID: pointID, PlanID: planID, PlanVersionID: versionID,
			}
			approval := model.PointEligibilityEvent{Scope: eligibility, Status: model.ApprovedEligibilityStatus, Revision: 1}
			if name == "revoked grant" {
				approval.Status, approval.Revision = model.RevokedEligibilityStatus, 2
			}

			pointQ.EXPECT().LatestEligibility(ctx, eligibility).Return(approval, nil).Once()
			if name == "revoked grant" {
				out, err := h.uc.LockPointActivationEvidence(ctx, tx, sources, scope)
				require.ErrorIs(t, err, model.ErrPointTermsNotCovered)
				require.Empty(t, out)
				return
			}

			planQ := mock.NewFinancingPlanTxQueryer(t)
			plans.EXPECT().Tx(tx).Return(planQ).Once()
			planQ.EXPECT().LockByID(ctx, planID).Return(model.FinancingPlan{
				ID: planID, Code: "test_plan", Status: model.ActiveFinancingPlanStatus, CurrentVersion: 1,
			}, nil).Once()
			planQ.EXPECT().GetVersion(ctx, planID, versionID).Return(model.FinancingPlanVersion{
				ID: versionID, PlanID: planID, Version: 1, InstallmentCount: 2, InitialPaymentRequired: true,
				ScheduleJSON: rawSchedule, PublishedAt: &h.now,
			}, nil).Once()
			if name == "missing consent" {
				h.agreements.masterConsents = h.agreements.masterConsents[:1]
			}

			if linkCase {
				activation := model.PointActivationEvidence{
					Master: legal.Master, Annex: legal.Annex,
					MasterConsentCommandID: h.agreements.masterConsents[0].CommandID,
					AnnexConsentCommandID:  h.agreements.masterConsents[1].CommandID,
					PlanVersionID:          versionID, ApprovalRevision: 1, Channel: point.SalesChannel,
					MerchantReferenceVersion: 4, MerchantObservedAt: h.now,
					SettlementDestination: model.SettlementDestinationReference{
						ID: model.ExternalSettlementDestinationID{4}, Version: 2, ObservedAt: h.now,
					},
					CommissionPolicy: policies.terms.CommissionPolicy, SettlementPolicy: policies.terms.SettlementPolicy,
				}
				if name == "changed activation policy" {
					activation.SettlementPolicy.Version = "stale"
				}

				out, err := h.uc.LockPointLinkPublicationEvidence(ctx, tx, sources, scope,
					func(_ context.Context, txGot repo.Tx, scopeGot model.MerchantPointPaymentLinkScope) (model.PointActivationEvidence, error) {
						require.Equal(t, tx, txGot)
						require.Equal(t, scope, scopeGot)
						return activation, nil
					},
				)
				if name == "changed activation policy" {
					require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
					require.Empty(t, out)
					return
				}

				require.NoError(t, err)
				require.Equal(t, point.LifecycleRevision, out.Local.Point.LifecycleRevision)
				require.Equal(t, activation.SettlementDestination, out.Activation.SettlementDestination)
				return
			}

			out, err := h.uc.LockPointActivationEvidence(ctx, tx, sources, scope)
			if name == "missing consent" {
				require.ErrorIs(t, err, ErrPointCheckoutLegalEvidenceRequired)
				require.Empty(t, out)
				return
			}

			require.NoError(t, err)
			require.Equal(t, point, out.Point)
			require.Equal(t, legal.Master, out.Master)
			require.Equal(t, legal.Annex, out.Annex)
			require.Equal(t, versionID, out.PlanVersionID)
			require.EqualValues(t, 1, out.ApprovalRevision)
			require.Equal(t, h.agreements.masterConsents[0].CommandID, out.Legal.MasterConsentCommandID)
			require.Equal(t, h.agreements.masterConsents[1].CommandID, out.Legal.AnnexConsentCommandID)
		})
	}
}
