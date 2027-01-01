package agreementuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type attributionReferenceFixture struct {
	merchant.ReferenceClient
	result merchant.MerchantRef
	err    error
	calls  int
}

func (f *attributionReferenceFixture) GetMerchant(_ context.Context, id model.ExternalMerchantID) (merchant.MerchantRef, error) {
	f.calls++
	out := f.result
	out.MerchantID = id
	return out, f.err
}

func attributionReference() *attributionReferenceFixture {
	return &attributionReferenceFixture{result: merchant.MerchantRef{
		ContractingSubjectID: fixtureContractingSubject, TradeName: "Current synthetic merchant",
		CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 4, ObservedAt: testNow,
	}}
}

func TestMerchantAcceptanceRequiresCurrentAttribution(t *testing.T) {
	for _, tc := range []struct {
		name            string
		mutate          func(*attributionReferenceFixture)
		mutateAgreement func(*model.Agreement)
		advanceFloor    bool
		contradiction   bool
		want            cerr.Code
	}{
		{name: "contracting party changed", mutate: func(ref *attributionReferenceFixture) {
			ref.result.ContractingSubjectID = model.ExternalSubjectID(uuid.New())
		}, want: cerr.CodeConflict},
		{name: "missing current subject", mutate: func(ref *attributionReferenceFixture) { ref.result.ContractingSubjectID = model.ExternalSubjectID{} }, want: cerr.CodeExternalServiceUnavailable},
		{name: "unavailable commercial reference", mutate: func(ref *attributionReferenceFixture) { ref.err = merchant.ErrDependencyUnavailable }, want: cerr.CodeExternalServiceUnavailable},
		{name: "durable floor already newer", advanceFloor: true, want: cerr.CodeExternalServiceUnavailable},
		{name: "different facts at the same version", contradiction: true, want: cerr.CodeExternalServiceUnavailable},
		{name: "missing frozen attribution", mutateAgreement: func(a *model.Agreement) { a.PartySnapshot = []byte("{}") }, want: cerr.CodeConflict},
		{name: "newer commercial version same party and completed replay"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			h := newHarness(t)
			h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)
			out, profile := h.merchantAgreement(t, 1)
			signer := model.SubjectID(uuid.New())
			h.approvedAuthority(t, signer, model.MerchantAgreementPartyType, profile.UUID())
			in := AcceptInput{CommandID: uuid.New(), AgreementID: out.Agreement.ID, Signer: signer,
				DocumentSHA256: out.Agreement.DocumentSHA256, TemplateVersion: out.Agreement.TemplateVersion}
			ref := attributionReference()
			h.uc.merchantReference = ref
			if tc.mutate != nil {
				tc.mutate(ref)
			}

			if tc.mutateAgreement != nil {
				agreement := h.agreements.agreements[out.Agreement.ID]
				tc.mutateAgreement(&agreement)
				h.agreements.agreements[agreement.ID] = agreement
			}

			if tc.advanceFloor {
				q := h.uc.merchantVersions.Tx(fakeTx{})
				_, err := q.Observe(ctx, repo.MerchantReferenceVersion{MerchantID: fixtureExternalMerchant, Version: 5})
				require.NoError(t, err)
			}

			if tc.contradiction {
				fact := ref.result
				fact.MerchantID = fixtureExternalMerchant
				fact.TradeName = "Different merchant facts"
				q := h.uc.merchantVersions.Tx(fakeTx{})
				_, err := q.Observe(ctx, fact.VersionObservation())
				require.NoError(t, err)
			}

			accepted, err := h.accept(ctx, in)
			if tc.want != "" {
				requireCode(t, err, tc.want)
				require.Empty(t, h.agreements.acceptances)
				require.Equal(t, model.PendingAcceptanceAgreementStatus, h.agreements.agreements[out.Agreement.ID].Status)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, accepted.Acceptance)
			ref.err = errors.New("closed provider after acceptance")
			old, err := h.accept(ctx, in)
			require.NoError(t, err)
			require.True(t, old.Replayed)
			require.Equal(t, accepted.Acceptance.ID, old.Acceptance.ID)
			require.Equal(t, 1, ref.calls)
		})
	}
}

func TestDelayedMerchantAgreementActivationRechecksContractingParty(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)
	profile := model.MerchantProfileID(uuid.New())
	in := merchantGenerateInput(h, profile, 1)
	later := h.now.Add(time.Hour)
	in.ValidFrom = &later
	generated, err := h.uc.GenerateAgreement(ctx, in)
	require.NoError(t, err)
	signer := model.SubjectID(uuid.New())
	h.approvedAuthority(t, signer, model.MerchantAgreementPartyType, profile.UUID())
	accepted, err := h.accept(ctx, AcceptInput{
		CommandID: uuid.New(), AgreementID: generated.Agreement.ID, Signer: signer,
		DocumentSHA256: generated.Agreement.DocumentSHA256, TemplateVersion: generated.Agreement.TemplateVersion,
	})
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, accepted.Agreement.Status)

	h.uc.clock = fixedClock(later)
	ref := attributionReference()
	ref.result.ContractingSubjectID = model.ExternalSubjectID(uuid.New())
	h.uc.merchantReference = ref
	activate := LifecycleInput{CommandID: uuid.New(), AgreementID: generated.Agreement.ID, Actor: h.admin}
	_, err = h.uc.Activate(ctx, activate)
	requireCode(t, err, cerr.CodeConflict)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, h.agreements.agreements[generated.Agreement.ID].Status)
	require.Len(t, h.agreements.acceptances, 1)
	ref.result.ContractingSubjectID = fixtureContractingSubject
	ref.result.AggregateVersion++
	activated, err := h.uc.Activate(ctx, activate)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, activated.Agreement.Status)
	ref.err = errors.New("closed provider after activation")
	replay, err := h.uc.Activate(ctx, activate)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, 2, ref.calls)
}
