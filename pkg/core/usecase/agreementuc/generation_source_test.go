package agreementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

func TestNewAuthoritativeGenerationSourceValidatesDependencies(t *testing.T) {
	h := newHarness(t)

	type dependencies struct {
		pool     repo.Pool
		profiles repo.MerchantProfile
		partners repo.BusinessPartner
		plans    repo.FinancingPlan
		merchant merchant.ReferenceClient
		legal    merchant.LegalReferenceClient
		identity identityorg.OrganizationClient
		policies AgreementPolicies
		clock    clock.Clock
	}
	valid := dependencies{
		pool:     fakePool{},
		profiles: h.uc.merchantProfiles,
		partners: mock.NewBusinessPartner(t),
		plans:    unusedGenerationPlans{},
		merchant: mock.NewMerchantReferenceClient(t),
		legal:    legalReferenceFunc(nil),
		identity: unusedGenerationIdentity{},
		policies: unusedGenerationPolicies{},
		clock:    h.uc.clock,
	}
	construct := func(deps dependencies) (*AuthoritativeGenerationSource, error) {
		return NewAuthoritativeGenerationSource(
			deps.pool,
			deps.profiles,
			merchantversions.New(),
			deps.partners,
			deps.plans,
			deps.merchant,
			deps.legal,
			deps.identity,
			deps.policies,
			model.AgreementPartyFacts{},
			deps.clock,
		)
	}
	source, err := construct(valid)
	require.NoError(t, err)
	require.NotNil(t, source)

	for _, tc := range []struct {
		want   string
		remove func(*dependencies)
	}{
		{want: "pool is required", remove: func(d *dependencies) { d.pool = nil }},
		{want: "merchant profile repository is required", remove: func(d *dependencies) { d.profiles = nil }},
		{want: "business partner repository is required", remove: func(d *dependencies) { d.partners = nil }},
		{want: "financing plan repository is required", remove: func(d *dependencies) { d.plans = nil }},
		{want: "merchant reference client is required", remove: func(d *dependencies) { d.merchant = nil }},
		{want: "merchant legal reference client is required", remove: func(d *dependencies) { d.legal = nil }},
		{want: "organization reference client is required", remove: func(d *dependencies) { d.identity = nil }},
		{want: "managed agreement policies is required", remove: func(d *dependencies) { d.policies = nil }},
		{want: "clock is required", remove: func(d *dependencies) { d.clock = nil }},
	} {
		t.Run(tc.want, func(t *testing.T) {
			deps := valid
			tc.remove(&deps)
			source, err := construct(deps)
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, source)
		})
	}
}

// The constructor does not query its collaborators. These stand-ins expose
// only their required interface and fail if an operation is called.
type unusedGenerationPlans struct{ repo.FinancingPlan }
type unusedGenerationIdentity struct{ identityorg.OrganizationClient }
type unusedGenerationPolicies struct{ AgreementPolicies }

type legalReferenceFunc func(context.Context, model.ExternalMerchantID, model.ExternalSubjectID) (merchant.LegalReference, error)

func (f legalReferenceFunc) GetMerchantLegalReference(ctx context.Context, id model.ExternalMerchantID, subject model.ExternalSubjectID) (merchant.LegalReference, error) {
	return f(ctx, id, subject)
}

func TestMerchantLegalEvidenceRevalidationUsesIndependentOpaqueRevision(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	profileID := model.MerchantProfileID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	subject := model.ExternalSubjectID(uuid.New())
	profiles := mock.NewMerchantProfile(t)
	query := mock.NewMerchantProfileConnQueryer(t)
	profiles.EXPECT().Conn(fakeConn{}).Return(query)
	query.EXPECT().GetByID(ctx, profileID).Return(model.MerchantProfile{ExternalMerchantID: merchantID}, nil)
	commercial := mock.NewMerchantReferenceClient(t)
	commercialRef := merchant.MerchantRef{
		MerchantID: merchantID, ContractingSubjectID: subject, AggregateVersion: 7,
		TradeName: "Not the legal name", CommercialStatus: merchant.OperationalStatusActive,
	}
	commercial.EXPECT().GetMerchant(ctx, merchantID).RunAndReturn(func(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error) {
		return commercialRef, nil
	})
	evidence := merchant.LegalReference{
		MerchantID: merchantID, ContractingSubjectID: subject,
		LegalDataVersion: "rev-z", EvidenceReference: "evidence-1",
		VerifiedAt: testNow.Add(-time.Hour), ObservedAt: testNow,
		Individual: &merchant.IndividualLegalParty{GivenName: "نام", FamilyName: "آزمایشی", NationalCode: "0012345678"},
	}
	var legalErr error
	source, err := NewAuthoritativeGenerationSource(
		fakePool{}, profiles, merchantversions.New(), mock.NewBusinessPartner(t), unusedGenerationPlans{}, commercial,
		legalReferenceFunc(func(_ context.Context, gotID model.ExternalMerchantID, gotSubject model.ExternalSubjectID) (merchant.LegalReference, error) {
			require.Equal(t, merchantID, gotID)
			require.Equal(t, subject, gotSubject)
			return evidence, legalErr
		}), unusedGenerationIdentity{}, unusedGenerationPolicies{},
		model.AgreementPartyFacts{LegalName: "BNPL", RegistrationID: "123", ExternalID: "issuer", Source: "config", SourceRevision: 1}, h.uc.clock,
	)
	require.NoError(t, err)
	input := GenerateInput{AgreementType: model.MerchantCooperationAgreementType, MerchantProfileID: &profileID}
	frozen, err := source.ResolveParties(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "نام آزمایشی", frozen.Name)
	require.Equal(t, "0012345678", frozen.Counterparty.MerchantLegal.NationalCode)
	require.Empty(t, frozen.Counterparty.RegistrationID)

	evidence.ObservedAt = testNow.Add(time.Minute)
	version, err := source.RevalidateMerchantLegalEvidence(ctx, input, frozen)
	require.NoError(t, err, "fresh observation alone must not alter legal evidence")
	require.EqualValues(t, 7, version)

	evidence.LegalDataVersion = "rev-a"
	_, err = source.RevalidateMerchantLegalEvidence(ctx, input, frozen)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, "rev-z", frozen.Counterparty.MerchantLegal.LegalDataVersion)

	legalErr = merchant.ErrContractingSubjectMismatch
	_, err = source.RevalidateMerchantLegalEvidence(ctx, input, frozen)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, subject, frozen.Counterparty.MerchantLegal.SubjectID)

	legalErr = merchant.ErrDependencyUnavailable
	_, err = source.RevalidateMerchantLegalEvidence(ctx, input, frozen)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.Equal(t, "rev-z", frozen.Counterparty.MerchantLegal.LegalDataVersion)

	legalErr = nil
	evidence.Individual = nil
	evidence.Company = &merchant.CompanyLegalParty{RegisteredName: "نام ثبتی شرکت", NationalIdentifier: "00123456789"}
	company, err := source.ResolveParties(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "نام ثبتی شرکت", company.Name)
	require.Equal(t, "00123456789", company.Counterparty.MerchantLegal.NationalIdentifier)
	require.Nil(t, company.Counterparty.MerchantLegal.CompanyRegistrationNumber)

	input.AgreementType = model.MerchantMasterAgreementType
	individual, corporate, registration := model.IndividualMerchantType, model.LegalEntityMerchantType, model.CompletedBaseRegistration
	commercialRef.MerchantType, commercialRef.BaseRegistration = &individual, &registration
	_, err = source.ResolveParties(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "company evidence must not be treated as an individual: %v", err)

	commercialRef.MerchantType = &corporate
	company, err = source.ResolveParties(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "00123456789", company.Counterparty.MerchantLegal.NationalIdentifier)

	commercialRef.MerchantType = nil
	_, err = source.ResolveParties(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "unknown registration type must not be inferred: %v", err)
}
