package agreementuc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestPreparePointTermsConsentTxFencesMerchantAndAnnex(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	profile := model.MerchantProfile{ID: model.MerchantProfileID{1}, ExternalMerchantID: model.ExternalMerchantID{2}}
	actor := model.SubjectID{3}
	point := model.MerchantAcceptancePoint{ID: model.MerchantAcceptancePointID{4}, MerchantProfileID: profile.ID}
	before := now.Add(-time.Hour)
	master := model.Agreement{
		ID: model.AgreementID{5}, MerchantProfileID: &profile.ID, PartyType: model.MerchantAgreementPartyType,
		AgreementType: model.MerchantMasterAgreementType, Status: model.ActiveAgreementStatus, GoverningSince: &before,
		TemplateID: model.AgreementTemplateID{6}, TemplateVersion: 1, DocumentSHA256: strings.Repeat("a", 64),
		DocumentStorageKey: "synthetic/master.pdf", DocumentContentType: pdfContentType, CreatedAt: before,
	}
	party, err := json.Marshal(model.AgreementPartySnapshot{
		Schema: model.AgreementSnapshotVersion, Name: "Test party",
		Issuer: model.AgreementPartyFacts{LegalName: "Test issuer", Source: "synthetic", ExternalID: "issuer", RegistrationID: "1", SourceRevision: 1},
		Counterparty: model.AgreementPartyFacts{
			LegalName: "Test party", Source: "merchant_legal_reference_v1", MerchantVersion: 1,
			MerchantLegal: &model.MerchantAgreementLegalFacts{
				MerchantID: profile.ExternalMerchantID, SubjectID: actor.AsExternalSubjectID(), Kind: "individual",
				NationalCode: "0100000005", LegalDataVersion: "v1", EvidenceReference: "test", VerifiedAt: before,
			},
		},
	})
	require.NoError(t, err)
	master.PartySnapshot = party
	annex := master
	annex.ID, annex.TemplateID = model.AgreementID{7}, model.AgreementTemplateID{8}
	annex.AgreementType, annex.Status, annex.GoverningSince = model.AcceptancePointCommercialAnnexAgreementType, model.PendingAcceptanceAgreementStatus, nil
	annex.AcceptancePointID, annex.MasterAgreementID = &point.ID, &master.ID
	annex.DocumentSHA256, annex.DocumentStorageKey = strings.Repeat("b", 64), "synthetic/annex.pdf"
	scope := model.PointEligibilityScope{MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{2}}
	annex.TermsSnapshot, err = json.Marshal(pointAnnexDraftSnapshot{MerchantAgreementTerms: model.MerchantAgreementTerms{Rows: []model.MerchantAgreementCommercialRow{{PlanID: scope.PlanID, PlanVersionID: scope.PlanVersionID}}}, ApprovalRevision: 3})
	require.NoError(t, err)
	ack := model.PointTermsAcknowledgment{
		Accepted: true, AgreementID: annex.ID, TemplateID: annex.TemplateID,
		TemplateVersion: annex.TemplateVersion, DocumentSHA256: annex.DocumentSHA256,
	}
	auth := permission.WithAuthContext(context.Background(), permission.AuthContext{
		SubjectID: actor, Permissions: []string{permission.AgreementsAcceptMerchant.Code},
	})
	selected := permission.WithMerchantWorkspace(auth, permission.MerchantWorkspace{
		MerchantID: profile.ExternalMerchantID, Scope: model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets},
	})
	other := permission.WithMerchantWorkspace(auth, permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID{9}, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	ctx := permission.WithMerchantWorkspace(auth, permission.MerchantWorkspace{
		MerchantID: profile.ExternalMerchantID, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})

	t.Run("selected outlets and another workspace cannot acknowledge", func(t *testing.T) {
		access := MerchantAccess{}
		_, err := access.PreparePointTermsConsentTx(auth, nil, nil, profile.ExternalMerchantID, ack)
		require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

		_, err = access.PreparePointTermsConsentTx(selected, nil, nil, profile.ExternalMerchantID, ack)
		require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

		_, err = access.PreparePointTermsConsentTx(other, nil, nil, profile.ExternalMerchantID, ack)
		require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	})

	t.Run("scoped command locks master before exact annex", func(t *testing.T) {
		tx := mock.NewTx(t)
		merchants, merchantQ := mock.NewMerchantProfile(t), mock.NewMerchantProfileTxQueryer(t)
		agreements, agreementQ := mock.NewAgreement(t), mock.NewAgreementTxQueryer(t)
		points, pointQ := mock.NewMerchantAcceptancePoint(t), mock.NewMerchantAcceptancePointTxQueryer(t)
		clk := mock.NewClock(t)
		access := MerchantAccess{uc: &UseCase{agreements: agreements, clock: clk}, merchantProfile: merchants}
		merchants.EXPECT().Tx(tx).Return(merchantQ).Once()
		agreements.EXPECT().Tx(tx).Return(agreementQ).Once()
		points.EXPECT().Tx(tx).Return(pointQ).Once()
		testifymock.InOrder(
			merchantQ.EXPECT().LockByMerchantID(ctx, profile.ExternalMerchantID).Return(profile, nil).Once(),
			agreementQ.EXPECT().GetByID(ctx, annex.ID).Return(annex, nil).Once(),
			pointQ.EXPECT().GetByID(ctx, profile.ID, point.ID).Return(point, nil).Once(),
			agreementQ.EXPECT().LockByID(ctx, master.ID).Return(master, nil).Once(),
			agreementQ.EXPECT().LockByID(ctx, annex.ID).Return(annex, nil).Once(),
			pointQ.EXPECT().LatestEligibility(ctx, scope).Return(model.PointEligibilityEvent{Scope: scope, Status: model.ApprovedEligibilityStatus, Revision: 3}, nil).Once(),
			clk.EXPECT().Now().Return(now).Once(),
		)

		draft, err := access.PreparePointTermsConsentTx(ctx, tx, points, profile.ExternalMerchantID, ack)
		require.NoError(t, err)
		require.Equal(t, actor, draft.Actor)
		require.Equal(t, profile.ID, draft.MerchantProfileID)
		require.Equal(t, point.ID, draft.AcceptancePointID)
		require.Equal(t, master.ID, draft.MasterAgreementID)
	})
}
