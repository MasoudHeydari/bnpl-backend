package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

func TestParticipationStatus_NoProfileOrRequest(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	auth := statusAuth()
	ctx := statusContext(t, merchantID, model.MerchantOutletScope{Kind: model.AllMerchantOutlets})
	uc, tx := newStatusReaderTest(t)
	profile := mock.NewMerchantProfileTxQueryer(t)
	profiles, ok := uc.merchantProfile.(*mock.MerchantProfile)
	require.True(t, ok)
	profiles.EXPECT().Tx(tx).Return(profile)
	profile.EXPECT().GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{}, statusNotFound())

	uc.requests = statusRequestRepo{query: statusRequestQuery{
		open: func(got model.ExternalMerchantID) (model.MerchantParticipationRequest, error) {
			require.Equal(t, merchantID, got)
			return model.MerchantParticipationRequest{}, statusNotFound()
		},
		history: func(got model.ExternalMerchantID, page pagination.KeysetRequest) []model.MerchantParticipationRequest {
			require.Equal(t, merchantID, got)
			require.Equal(t, pagination.KeysetRequest{Limit: 1, Order: pagination.OrderDesc}, page)
			return nil
		},
	}}

	got, err := uc.GetStatus(ctx, auth)
	require.NoError(t, err)
	require.False(t, got.Participation.Exists)
	require.False(t, got.MerchantProfile.Exists)
	require.False(t, got.Readiness.LocalReady)
	require.False(t, got.Readiness.CommercialTermsReady)
	require.Equal(t, "unknown", got.Readiness.SettlementReadiness)
	require.NotNil(t, got.NextActions)
	require.NotNil(t, got.FinancingEligibility)
	require.NotNil(t, got.PurchaseChannelEligibility)
	require.Equal(t, []StatusBlocker{
		{Code: "PARTICIPATION_NOT_SUBMITTED"},
		{Code: "MERCHANT_COMMERCIAL_TERMS_REQUIRED"},
		{Code: "SETTLEMENT_READINESS_UNCONFIRMED"},
	}, got.Blockers)
}

func TestParticipationStatus_RequiresAuthorizedMerchantWideWorkspace(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	for _, name := range []string{"missing workspace", "selected outlet", "missing permission"} {
		t.Run(name, func(t *testing.T) {
			auth := statusAuth()
			ctx := t.Context()
			switch name {
			case "selected outlet":
				ctx = statusContext(t, merchantID, model.MerchantOutletScope{
					Kind:      model.SelectedMerchantOutlets,
					OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.New())},
				})

			case "missing permission":
				auth.Permissions = nil
				ctx = statusContext(t, merchantID, model.MerchantOutletScope{Kind: model.AllMerchantOutlets})
			}

			uc := &UseCase{pool: mock.NewPool(t)}
			got, err := uc.GetStatus(ctx, auth)
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, cerr.CodeForbidden) || cerr.IsCode(err, cerr.CodeUnauthorized))
			require.Zero(t, got)
		})
	}
}

func TestParticipationStatus_CurrentApprovalPrecedesHistoricalAndOpen(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	profileID := model.MerchantProfileID(uuid.New())
	request := model.MerchantParticipationRequest{
		ID:                 model.MerchantParticipationRequestID(uuid.New()),
		MerchantProfileID:  &profileID,
		ExternalMerchantID: merchantID,
		Status:             model.ApprovedMerchantParticipationRequestStatus,
	}
	q := statusRequestQuery{
		approved: func(filter repo.MerchantParticipationRequestListFilter, page pagination.KeysetRequest) []model.MerchantParticipationRequest {
			require.Equal(t, &merchantID, filter.ExternalMerchantID)
			require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, filter.Status)
			require.Equal(t, pagination.KeysetRequest{Limit: 1, Order: pagination.OrderDesc}, page)
			return []model.MerchantParticipationRequest{request}
		},
	}

	got, err := currentStatusRequest(t.Context(), q, merchantID, profileID)
	require.NoError(t, err)
	require.Equal(t, request.ID, got.ID)
}

func TestParticipationStatus_PrefersOpenThenLatestSubmission(t *testing.T) {
	t.Parallel()

	merchantID := model.ExternalMerchantID(uuid.New())
	for _, status := range []model.MerchantParticipationRequestStatus{
		model.SubmittedMerchantParticipationRequestStatus,
		model.UnderReviewMerchantParticipationRequestStatus,
		model.RejectedMerchantParticipationRequestStatus,
		model.WithdrawnMerchantParticipationRequestStatus,
	} {
		t.Run(string(status), func(t *testing.T) {
			want := model.MerchantParticipationRequest{
				ID:                 model.MerchantParticipationRequestID(uuid.New()),
				Status:             status,
				ExternalMerchantID: merchantID,
			}
			q := statusRequestQuery{}
			switch status {
			case model.SubmittedMerchantParticipationRequestStatus, model.UnderReviewMerchantParticipationRequestStatus:
				q.open = func(got model.ExternalMerchantID) (model.MerchantParticipationRequest, error) {
					require.Equal(t, merchantID, got)
					return want, nil
				}

			default:
				q.open = func(got model.ExternalMerchantID) (model.MerchantParticipationRequest, error) {
					require.Equal(t, merchantID, got)
					return model.MerchantParticipationRequest{}, statusNotFound()
				}
				q.history = func(got model.ExternalMerchantID, page pagination.KeysetRequest) []model.MerchantParticipationRequest {
					require.Equal(t, merchantID, got)
					require.Equal(t, pagination.KeysetRequest{Limit: 1, Order: pagination.OrderDesc}, page)
					return []model.MerchantParticipationRequest{want}
				}
			}

			got, err := currentStatusRequest(t.Context(), q, merchantID, model.MerchantProfileID{})
			require.NoError(t, err)
			require.Equal(t, want.ID, got.ID)
			require.Equal(t, status, got.Status)
		})
	}
}

func TestParticipationStatus_OutletAndChannelMustMatch(t *testing.T) {
	t.Parallel()

	profileID := model.MerchantProfileID(uuid.New())
	physical := model.MerchantOutlet{
		MerchantProfileID: profileID,
		Status:            model.ActiveOutletStatus,
		CommercialStatus:  model.ActiveOutletCommercialStatus,
		Presences:         []model.OutletPresence{model.OutletPresencePhysical},
	}
	prepOnly := physical
	prepOnly.Presences = []model.OutletPresence{model.OutletPresenceVirtual}
	prepOnly.OrderPreparationOnly = true
	foreign := prepOnly
	foreign.OrderPreparationOnly = false
	foreign.MerchantProfileID = model.MerchantProfileID(uuid.New())
	physicalOK, virtualOK := sellingOutletPresences(profileID, []model.MerchantOutlet{physical, prepOnly, foreign})
	require.True(t, physicalOK)
	require.False(t, virtualOK)

	out := StatusOutput{}
	approved, ready := out.loadChannelStatus([]model.MerchantPurchaseChannelEligibility{
		{Channel: model.OnlinePurchaseChannel, Status: model.ApprovedEligibilityStatus},
	}, physicalOK, virtualOK)
	require.True(t, approved)
	require.False(t, ready)
	approved, ready = out.loadChannelStatus([]model.MerchantPurchaseChannelEligibility{
		{Channel: model.POSPurchaseChannel, Status: model.ApprovedEligibilityStatus},
	}, physicalOK, virtualOK)
	require.True(t, approved)
	require.True(t, ready)
}

func statusNotFound() error {
	const op = "merchantparticipationuc.statusNotFound"
	return cerr.ResourceNotFound(fmt.Errorf("%s: no fixture row", op))
}

func statusAuth() permission.AuthContext {
	return permission.AuthContext{
		SubjectID:   model.SubjectID(uuid.New()),
		Permissions: []string{permission.MerchantParticipationsReadMerchant.Code},
	}
}

func statusContext(t *testing.T, merchantID model.ExternalMerchantID, scope model.MerchantOutletScope) context.Context {
	t.Helper()

	return permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{MerchantID: merchantID, Scope: scope})
}

func newStatusReaderTest(t *testing.T) (*UseCase, *mock.Tx) {
	t.Helper()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Once()
	conn.EXPECT().ReadSnapshot(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		}).Once()

	return &UseCase{
		pool:            pool,
		merchantProfile: mock.NewMerchantProfile(t),
		clock:           adapterclock.NewFixed(time.Unix(0, 0), time.UTC),
		versions:        merchantversions.New(),
	}, tx
}

func TestParticipationStatus_AgreementUsesDocumentBoundAcceptance(t *testing.T) {
	t.Parallel()

	now := time.Unix(100, 0).UTC()
	governing := now.Add(-time.Minute)
	subject := model.ExternalSubjectID(uuid.New())
	profile := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		ExternalSubjectID:  &subject,
		AggregateVersion:   4,
		Status:             model.ActiveMerchantStatus,
		Jurisdiction:       model.IRJurisdiction,
		Currency:           model.IRRCurrency,
		Currencies:         []model.Currency{model.IRRCurrency},
		FundingModels:      []model.FundingModel{model.PlatformFundedFundingModel},
		SettlementModels:   []model.SettlementModel{model.DirectSettlementModel},
		RiskTier:           model.LowRiskTier,
		MaxAmountMinor:     10_000_000,
		MaxTenureMonths:    4,
	}
	snapshot, err := agreementfixture.MerchantPartySnapshot(profile.ExternalMerchantID, subject, 4, now)
	require.NoError(t, err)
	head := model.Agreement{
		ID:                      model.AgreementID(uuid.New()),
		Status:                  model.ActiveAgreementStatus,
		GoverningSince:          &governing,
		DocumentStorageKey:      "internal/example",
		DocumentSHA256:          "current",
		PartySnapshot:           snapshot,
		TemplateVersion:         2,
		RequiredAcceptanceCount: 1,
	}
	pending := model.Agreement{
		ID:            model.AgreementID(uuid.New()),
		Status:        model.PendingAcceptanceAgreementStatus,
		PartySnapshot: snapshot,
	}
	for _, tc := range []struct {
		name                 string
		digest               string
		agreementPermission  bool
		wantEffective        bool
		wantTermsMissing     bool
		wantFinancingBlocked bool
		financing            []statusFinancingFixture
		wantAcceptance       bool
		floor                int64
		mutate               func(*model.MerchantProfile, *model.Agreement, *model.Agreement)
		blocker              string
	}{
		{
			name: "stale against independent official floor", digest: "current", agreementPermission: true, floor: 5,
			blocker: "MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE",
		},
		{
			name: "caught up same subject", digest: "current", agreementPermission: true, floor: 5,
			wantEffective: true, wantAcceptance: true,
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) {
				profile.AggregateVersion = 5
			},
		},
		{
			name: "caught up different subject", digest: "current", agreementPermission: true, floor: 5,
			blocker: "AGREEMENT_CONTRACTING_SUBJECT_MISMATCH",
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) {
				profile.AggregateVersion = 5
				different := model.ExternalSubjectID(uuid.New())
				profile.ExternalSubjectID = &different
			},
		},
		{name: "acceptance for current document", digest: "current", agreementPermission: true, wantEffective: true, wantAcceptance: true},
		{
			name: "otherwise ready but terms not issued", digest: "current", wantEffective: true, wantTermsMissing: true, wantAcceptance: true,
			mutate:  func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.MaxTenureMonths = 0 },
			blocker: "MERCHANT_COMMERCIAL_TERMS_REQUIRED",
		},
		{
			name: "otherwise ready but terms currency inconsistent", digest: "current", wantEffective: true, wantTermsMissing: true, wantAcceptance: true,
			mutate:  func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.Currencies = nil },
			blocker: "MERCHANT_COMMERCIAL_TERMS_REQUIRED",
		},
		{
			name: "one month cap rejects four installments over three months", digest: "current", wantEffective: true, wantAcceptance: true,
			wantFinancingBlocked: true, blocker: "FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS",
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.MaxTenureMonths = 1 },
		},
		{
			name: "three month cap accepts four installments over three months", digest: "current", wantEffective: true, wantAcceptance: true,
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.MaxTenureMonths = 3 },
		},
		{
			name: "compatible next month remains ready alongside incompatible installments", digest: "current", wantEffective: true, wantAcceptance: true,
			mutate:    func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.MaxTenureMonths = 1 },
			financing: []statusFinancingFixture{statusUpfrontFixture(), statusMonthlyFixture()},
		},
		{
			name: "deferred installments at the cap remain ready", digest: "current", wantEffective: true, wantAcceptance: true,
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.MaxTenureMonths = 3 },
			financing: []statusFinancingFixture{{
				kind: model.PayInInstallmentsCreditKind, count: 3, status: model.ApprovedEligibilityStatus,
				currentVersion: 1,
			}},
		},
		{
			name: "revocation of last compatible plan leaves incompatible approval visible", digest: "current", wantEffective: true, wantAcceptance: true,
			wantFinancingBlocked: true, blocker: "FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS",
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) { profile.MaxTenureMonths = 1 },
			financing: []statusFinancingFixture{statusUpfrontFixture(), {
				kind: model.PayNextMonthCreditKind, count: 1, status: model.RevokedEligibilityStatus,
				currentVersion: 1,
			}},
		},
		{
			name: "approval for previous version is not ready", digest: "current", wantEffective: true, wantAcceptance: true,
			wantFinancingBlocked: true, blocker: "FINANCING_ELIGIBILITY_REQUIRED",
			financing: []statusFinancingFixture{{
				kind: model.PayInInstallmentsCreditKind, count: 4, upfront: true, status: model.ApprovedEligibilityStatus,
				currentVersion: 2,
			}},
		},
		{name: "old document is not a valid signature", digest: "old", wantAcceptance: true},
		{
			name: "different current subject", digest: "current", agreementPermission: true,
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) {
				different := model.ExternalSubjectID(uuid.New())
				profile.ExternalSubjectID = &different
			},
			blocker: "AGREEMENT_CONTRACTING_SUBJECT_MISMATCH",
		},
		{
			name: "current subject absent", digest: "current", agreementPermission: true,
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) {
				profile.ExternalSubjectID = nil
			},
			blocker: "MERCHANT_CONTRACTING_SUBJECT_UNCONFIRMED",
		},
		{
			name: "frozen legal attribution missing", digest: "current", agreementPermission: true,
			mutate: func(_ *model.MerchantProfile, head, pending *model.Agreement) {
				head.PartySnapshot, pending.PartySnapshot = nil, nil
			},
			blocker: "AGREEMENT_LEGAL_ATTRIBUTION_UNCONFIRMED",
		},
		{
			name: "known stale local reference", digest: "current", agreementPermission: true,
			mutate: func(profile *model.MerchantProfile, _, _ *model.Agreement) {
				profile.AggregateVersion--
			},
			blocker: "MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE",
		},
		{
			name: "only pending attribution missing", digest: "current", agreementPermission: true, wantEffective: true,
			mutate: func(_ *model.MerchantProfile, _, pending *model.Agreement) {
				pending.PartySnapshot = nil
			},
			blocker: "AGREEMENT_LEGAL_ATTRIBUTION_UNCONFIRMED",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile, head, pending := profile, head, pending
			if tc.mutate != nil {
				tc.mutate(&profile, &head, &pending)
			}

			uc, tx := newStatusReaderTest(t)
			profiles, ok := uc.merchantProfile.(*mock.MerchantProfile)
			require.True(t, ok)
			profileQ := mock.NewMerchantProfileTxQueryer(t)
			profiles.EXPECT().Tx(tx).Return(profileQ).Once()
			profileQ.EXPECT().GetByMerchantID(testifymock.Anything, profile.ExternalMerchantID).Return(profile, nil).Once()
			uc.requests = statusRequestRepo{query: statusRequestQuery{
				approved: func(filter repo.MerchantParticipationRequestListFilter, _ pagination.KeysetRequest) []model.MerchantParticipationRequest {
					require.Equal(t, &profile.ExternalMerchantID, filter.ExternalMerchantID)
					require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, filter.Status)
					return []model.MerchantParticipationRequest{{
						ID:                 model.MerchantParticipationRequestID(uuid.New()),
						MerchantProfileID:  &profile.ID,
						ExternalMerchantID: profile.ExternalMerchantID,
						Status:             model.ApprovedMerchantParticipationRequestStatus,
					}}
				},
			}}
			agreements := statusAgreementRepo{query: statusAgreementQuery{
				head: func(id model.MerchantProfileID, kind model.AgreementType, at time.Time) model.Agreement {
					require.Equal(t, profile.ID, id)
					require.Equal(t, model.MerchantCooperationAgreementType, kind)
					require.Equal(t, now, at)
					return head
				},
				acceptances: func(id model.AgreementID) []model.AgreementAcceptance {
					require.Equal(t, head.ID, id)
					return []model.AgreementAcceptance{{
						AgreementID:     head.ID,
						DocumentSHA256:  tc.digest,
						TemplateVersion: head.TemplateVersion,
						SignerSubjectID: model.SubjectID(uuid.New()),
					}}
				},
				pending: func(filter repo.AgreementListFilter) []model.Agreement {
					require.Equal(t, &profile.ID, filter.MerchantProfileID)
					require.Equal(t, model.PendingAcceptanceAgreementStatus, filter.Status)
					require.Equal(t, model.MerchantCooperationAgreementType, filter.AgreementType)
					return []model.Agreement{pending}
				},
			}}

			versions := mock.NewMerchantReferenceVersions(t)
			versionQ := mock.NewMerchantReferenceVersionTxQueryer(t)
			versions.EXPECT().Tx(tx).Return(versionQ).Once()
			var floor *int64
			if tc.floor != 0 {
				floor = &tc.floor
			}

			versionQ.EXPECT().OfficialMerchantFloor(testifymock.Anything, profile.ExternalMerchantID).Return(floor, nil).Once()
			uc.versions = versions
			uc.agreements = agreements
			uc.clock = adapterclock.NewFixed(now, time.UTC)
			fixtures := tc.financing
			if len(fixtures) == 0 {
				fixtures = []statusFinancingFixture{statusUpfrontFixture()}
			}

			uc.statusRead = otherwiseReadyStatusRepositories(
				t,
				tx,
				profile,
				now,
				fixtures,
			)
			auth := statusAuth()
			if tc.agreementPermission {
				auth.Permissions = append(auth.Permissions, permission.AgreementsReadMerchant.Code, permission.AgreementsAcceptMerchant.Code)
			}

			ctx := statusContext(t, profile.ExternalMerchantID, model.MerchantOutletScope{Kind: model.AllMerchantOutlets})
			got, err := uc.GetStatus(ctx, auth)
			require.NoError(t, err)
			require.Equal(t, tc.wantEffective, got.Agreement.Effective)
			require.Equal(t, !tc.wantTermsMissing, got.Readiness.CommercialTermsReady)
			require.Equal(t, tc.wantEffective && !tc.wantTermsMissing && !tc.wantFinancingBlocked, got.Readiness.LocalReady)
			require.Len(t, got.FinancingEligibility, len(fixtures))
			for i, fixture := range fixtures {
				require.Equal(t, fixture.status, got.FinancingEligibility[i].Status)
				require.Equal(t, fixture.currentVersion == 1, got.FinancingEligibility[i].Current)
			}

			if !tc.wantFinancingBlocked {
				require.NotContains(t, got.Blockers, StatusBlocker{Code: "FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS"})
			}

			require.Equal(t, "unknown", got.Readiness.SettlementReadiness)
			require.Equal(t, head.Status, got.Agreement.Status)
			require.Equal(t, tc.wantAcceptance, got.Agreement.AcceptanceRequired)
			if tc.agreementPermission && tc.wantAcceptance {
				require.Equal(t, &pending.ID, got.Agreement.PendingAgreementID)
				require.Contains(t, got.NextActions, "review_agreement_for_acceptance")
			} else {
				require.Nil(t, got.Agreement.PendingAgreementID)
				require.NotContains(t, got.NextActions, "review_agreement_for_acceptance")
			}

			if tc.blocker != "" {
				require.Contains(t, got.Blockers, StatusBlocker{Code: tc.blocker})
			}
		})
	}
}

type statusFinancingFixture struct {
	kind           model.CreditKind
	count          int
	upfront        bool
	status         model.EligibilityStatus
	currentVersion int
}

func statusUpfrontFixture() statusFinancingFixture {
	return statusFinancingFixture{
		kind: model.PayInInstallmentsCreditKind, count: 4, upfront: true,
		status: model.ApprovedEligibilityStatus, currentVersion: 1,
	}
}

func statusMonthlyFixture() statusFinancingFixture {
	return statusFinancingFixture{
		kind: model.PayNextMonthCreditKind, count: 1, status: model.ApprovedEligibilityStatus, currentVersion: 1,
	}
}

func otherwiseReadyStatusRepositories(
	t *testing.T,
	tx *mock.Tx,
	profile model.MerchantProfile,
	now time.Time,
	fixtures []statusFinancingFixture,
) StatusRepositories {
	t.Helper()

	outlets := mock.NewMerchantOutlet(t)
	outletQ := mock.NewMerchantOutletTxQueryer(t)
	outlets.EXPECT().Tx(tx).Return(outletQ).Once()
	outletQ.EXPECT().ListByMerchantID(testifymock.Anything, profile.ExternalMerchantID).
		Return([]model.MerchantOutlet{{
			MerchantProfileID: profile.ID,
			Status:            model.ActiveOutletStatus,
			CommercialStatus:  model.ActiveOutletCommercialStatus,
			Presences:         []model.OutletPresence{model.OutletPresencePhysical},
		}}, nil).Once()

	rows := make([]model.MerchantFinancingEligibility, 0, len(fixtures))
	plans := make(map[model.FinancingPlanID]model.FinancingPlan, len(fixtures))
	versions := make(map[model.FinancingPlanVersionID]model.FinancingPlanVersion, len(fixtures))
	for _, fixture := range fixtures {
		plan := model.FinancingPlan{
			ID:             model.FinancingPlanID(uuid.New()),
			CreditKind:     fixture.kind,
			Status:         model.ActiveFinancingPlanStatus,
			CurrentVersion: fixture.currentVersion,
		}
		schedule, err := model.DefaultFinancingSchedule(plan.CreditKind, fixture.count, fixture.upfront)
		require.NoError(t, err)
		raw, err := json.Marshal(schedule)
		require.NoError(t, err)
		version := model.FinancingPlanVersion{
			ID:                     model.FinancingPlanVersionID(uuid.New()),
			PlanID:                 plan.ID,
			Version:                1,
			InstallmentCount:       fixture.count,
			InitialPaymentRequired: fixture.upfront,
			ScheduleJSON:           raw,
			PublishedAt:            &now,
		}
		plans[plan.ID] = plan
		versions[version.ID] = version
		rows = append(rows, model.MerchantFinancingEligibility{
			MerchantProfileID:      profile.ID,
			FinancingPlanID:        plan.ID,
			FinancingPlanVersionID: version.ID,
			Status:                 fixture.status,
		})
	}

	return StatusRepositories{
		Outlets: outlets,
		Financing: statusFinancingRepo{query: statusFinancingQuery{
			rows: func(id model.MerchantProfileID, filter model.EligibilityStatus) []model.MerchantFinancingEligibility {
				require.Equal(t, profile.ID, id)
				require.Empty(t, filter)
				return rows
			},
		}},
		Plans: statusPlanRepo{query: statusPlanQuery{
			plan: func(id model.FinancingPlanID) model.FinancingPlan {
				plan, ok := plans[id]
				require.True(t, ok)
				return plan
			},
			version: func(id model.FinancingPlanID, versionID model.FinancingPlanVersionID) model.FinancingPlanVersion {
				version, ok := versions[versionID]
				require.True(t, ok)
				require.Equal(t, id, version.PlanID)
				return version
			},
		}},
		Channels: statusChannelRepo{query: statusChannelQuery{
			rows: func(id model.MerchantProfileID, filter model.EligibilityStatus) []model.MerchantPurchaseChannelEligibility {
				require.Equal(t, profile.ID, id)
				require.Empty(t, filter)
				return []model.MerchantPurchaseChannelEligibility{{
					Channel: model.POSPurchaseChannel,
					Status:  model.ApprovedEligibilityStatus,
				}}
			},
		}},
	}
}

func TestParticipationStatus_FinancingRequiresExactCurrentPublishedVersion(t *testing.T) {
	t.Parallel()

	profile := model.MerchantProfileID(uuid.New())
	plan := model.FinancingPlan{
		ID:             model.FinancingPlanID(uuid.New()),
		CreditKind:     model.PayInInstallmentsCreditKind,
		Status:         model.ActiveFinancingPlanStatus,
		CurrentVersion: 2,
	}
	publishedAt := time.Unix(100, 0).UTC()
	schedule, err := model.DefaultFinancingSchedule(plan.CreditKind, 4, true)
	require.NoError(t, err)
	raw, err := json.Marshal(schedule)
	require.NoError(t, err)

	for _, tc := range []struct {
		name      string
		version   int
		approved  bool
		published bool
		wantReady bool
	}{
		{name: "historic approval", version: 1, approved: true, published: true},
		{name: "current approval", version: 2, approved: true, published: true, wantReady: true},
		{name: "current requested", version: 2, published: true},
		{name: "unpublished", version: 2, approved: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version := model.FinancingPlanVersion{
				ID:                     model.FinancingPlanVersionID(uuid.New()),
				PlanID:                 plan.ID,
				Version:                tc.version,
				InstallmentCount:       4,
				InitialPaymentRequired: true,
				ScheduleJSON:           raw,
			}
			if tc.published {
				version.PublishedAt = &publishedAt
			}

			row := model.MerchantFinancingEligibility{
				MerchantProfileID:      profile,
				FinancingPlanID:        plan.ID,
				FinancingPlanVersionID: version.ID,
				Status:                 model.RequestedEligibilityStatus,
			}
			if tc.approved {
				row.Status = model.ApprovedEligibilityStatus
			}

			tx := mock.NewTx(t)
			financing := statusFinancingRepo{query: statusFinancingQuery{
				rows: func(id model.MerchantProfileID, filter model.EligibilityStatus) []model.MerchantFinancingEligibility {
					require.Equal(t, profile, id)
					require.Empty(t, filter)
					return []model.MerchantFinancingEligibility{row}
				},
			}}
			plans := statusPlanRepo{query: statusPlanQuery{
				plan: func(id model.FinancingPlanID) model.FinancingPlan {
					require.Equal(t, plan.ID, id)
					return plan
				},
				version: func(id model.FinancingPlanID, versionID model.FinancingPlanVersionID) model.FinancingPlanVersion {
					require.Equal(t, plan.ID, id)
					require.Equal(t, version.ID, versionID)
					return version
				},
			}}

			uc := &UseCase{statusRead: StatusRepositories{Financing: financing, Plans: plans}}
			got := StatusOutput{}
			ready, err := uc.loadFinancingStatus(t.Context(), tx, model.MerchantProfile{ID: profile}, &got)
			require.NoError(t, err)
			require.Equal(t, tc.wantReady, ready)
			require.Equal(t, []FinancingSummary{{
				FinancingPlanID:        plan.ID,
				FinancingPlanVersionID: version.ID,
				Status:                 row.Status,
				Current:                tc.published && tc.version == plan.CurrentVersion,
			}}, got.FinancingEligibility)
		})
	}
}
