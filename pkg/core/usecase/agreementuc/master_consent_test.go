package agreementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestMasterConsentRejectsBothActorsAfterContractingPartyChange(t *testing.T) {
	h, issuerCtx, drafts, draftQ, issueInput, sealed := masterGenerationFixture(t)
	drafts.EXPECT().Tx(fakeTx{}).Return(draftQ).Once()
	draftQ.EXPECT().GetByID(issuerCtx, issueInput.MerchantID, issueInput.DraftID).Return(sealed, nil).Once()
	issued, err := h.uc.GenerateMerchantMaster(issuerCtx, drafts, issueInput)
	require.NoError(t, err)

	oldActor := model.SubjectID(fixtureContractingSubject.UUID())
	currentActor := model.SubjectID{7}
	tenant, contextID := model.TenantID{1}, model.ContextID{2}
	caller := func(subject model.SubjectID) context.Context {
		auth := permission.WithAuthContext(context.Background(), permission.AuthContext{
			SubjectID: subject, TenantID: tenant, ContextID: contextID,
			Permissions: []string{permission.AgreementsAcceptMerchant.Code},
		})
		return permission.WithMerchantWorkspace(auth, permission.MerchantWorkspace{
			MerchantID: issueInput.MerchantID, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
	}
	previousCtx, currentCtx := caller(oldActor), caller(currentActor)
	provider := mock.NewMerchantReferenceClient(t)
	individual, registration := model.IndividualMerchantType, model.CompletedBaseRegistration
	provider.EXPECT().GetMerchant(previousCtx, issueInput.MerchantID).Return(merchant.MerchantRef{
		MerchantID: issueInput.MerchantID, ContractingSubjectID: currentActor.AsExternalSubjectID(),
		AggregateVersion: 2, CommercialStatus: merchant.OperationalStatusActive,
		MerchantType: &individual, BaseRegistration: &registration,
	}, nil).Once()
	legal := mock.NewLegalReferenceClient(t)
	legal.EXPECT().GetMerchantLegalReference(previousCtx, issueInput.MerchantID, currentActor.AsExternalSubjectID()).Return(merchant.LegalReference{
		MerchantID: issueInput.MerchantID, ContractingSubjectID: currentActor.AsExternalSubjectID(),
		LegalDataVersion: "current-v2", EvidenceReference: "synthetic-current-party",
		VerifiedAt: h.now.Add(-time.Hour), ObservedAt: h.now,
		Individual: &merchant.IndividualLegalParty{GivenName: "Current", FamilyName: "Party", NationalCode: "1000000028"},
	}, nil).Once()
	h.uc.generationSource = &AuthoritativeGenerationSource{
		pool: fakePool{}, profiles: h.uc.merchantProfiles,
		merchant: provider, legal: legal, clock: h.uc.clock,
		issuer: model.AgreementPartyFacts{
			LegalName: "Test issuer", Source: "test", ExternalID: "issuer", RegistrationID: "1", SourceRevision: 1,
		},
	}
	access, err := NewMerchantAccess(h.uc, fakePool{}, h.uc.merchantProfiles)
	require.NoError(t, err)
	ack := model.PointTermsAcknowledgment{
		Accepted: true, AgreementID: issued.Agreement.ID, TemplateID: issued.Agreement.TemplateID,
		TemplateVersion: issued.Agreement.TemplateVersion, DocumentSHA256: issued.Agreement.DocumentSHA256,
	}

	_, err = access.RecordMerchantMasterConsent(previousCtx, issueInput.MerchantID, uuid.New(), ack)
	requireCode(t, err, cerr.CodeConflict)
	require.ErrorContains(t, err, "merchant contracting party or legal evidence changed")
	_, err = access.RecordMerchantMasterConsent(currentCtx, issueInput.MerchantID, uuid.New(), ack)
	requireCode(t, err, cerr.CodeForbidden)
	require.Empty(t, h.agreements.masterConsents)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, h.agreements.agreements[issued.Agreement.ID].Status)
}
