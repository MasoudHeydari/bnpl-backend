package agreementuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type fakeMerchantLifecycleProfiles struct{ repo.MerchantProfile }

func (fakeMerchantLifecycleProfiles) Tx(repo.Tx) repo.MerchantProfileTxQueryer {
	return fakeMerchantLifecycleProfilesQ{}
}

func (fakeMerchantLifecycleProfiles) Conn(repo.Conn) repo.MerchantProfileConnQueryer {
	return fakeMerchantLifecycleProfilesQ{}
}

type fakeMerchantLifecycleProfilesQ struct{ repo.MerchantProfileTxQueryer }

// Agreement lifecycle fixtures use singular profile reads; unexpected batch
// reads must fail rather than silently return invented merchants.
func (fakeMerchantLifecycleProfilesQ) GetByIDs(context.Context, []model.MerchantProfileID) ([]model.MerchantProfile, error) {
	return nil, errors.New("unexpected batch merchant profile read")
}

func (fakeMerchantLifecycleProfilesQ) LockByID(ctx context.Context, id model.MerchantProfileID) (model.MerchantProfile, error) {
	return fakeMerchantLifecycleProfilesQ{}.GetByID(ctx, id)
}

func (fakeMerchantLifecycleProfilesQ) GetByID(_ context.Context, id model.MerchantProfileID) (model.MerchantProfile, error) {
	subject := fixtureContractingSubject
	return model.MerchantProfile{ID: id, ExternalMerchantID: fixtureExternalMerchant, ExternalSubjectID: &subject, AggregateVersion: 1}, nil
}

func (q agreementQ) FindGoverningHead(_ context.Context, scope model.Agreement) (model.Agreement, error) {
	for _, a := range q.s.agreements {
		if a.GoverningSince == nil || a.SupersededAt != nil || a.AgreementType != scope.AgreementType {
			continue
		}

		if scope.AgreementType == model.AcceptancePointCommercialAnnexAgreementType {
			if scope.AnnexPlanID == nil || a.AnnexPlanID == nil || *scope.AnnexPlanID != *a.AnnexPlanID ||
				scope.AcceptancePointID == nil || a.AcceptancePointID == nil || *scope.AcceptancePointID != *a.AcceptancePointID {
				continue
			}
		}

		switch {
		case scope.MerchantProfileID != nil && a.MerchantProfileID != nil && *scope.MerchantProfileID == *a.MerchantProfileID:
			return a, nil

		case scope.BusinessPartnerID != nil && a.BusinessPartnerID != nil && *scope.BusinessPartnerID == *a.BusinessPartnerID &&
			scope.GuaranteedLimitCurrency == a.GuaranteedLimitCurrency:
			return a, nil
		}
	}

	return model.Agreement{}, notFound()
}

func (q agreementQ) Supersede(ctx context.Context, id model.AgreementID, at time.Time) error {
	a, err := q.GetByID(ctx, id)
	if err != nil {
		return err
	}

	if a.GoverningSince == nil || a.SupersededAt != nil {
		return conflict()
	}

	a.SupersededAt = &at
	if a.Status == model.ActiveAgreementStatus || a.Status == model.SuspendedAgreementStatus {
		a.Status = model.SupersededAgreementStatus
	}

	q.s.agreements[id] = a
	return nil
}

func TestIndependentFinancingPlanAnnexHeads(t *testing.T) {
	h := newHarness(t)
	profile := model.MerchantProfileID{1}
	point := model.MerchantAcceptancePointID{2}
	planA, planB := model.FinancingPlanID{3}, model.FinancingPlanID{4}
	versionA, versionB := model.FinancingPlanVersionID{5}, model.FinancingPlanVersionID{6}
	a := model.Agreement{
		ID: model.AgreementID{7}, AgreementType: model.AcceptancePointCommercialAnnexAgreementType,
		MerchantProfileID: &profile, AcceptancePointID: &point, AnnexPlanID: &planA,
		AnnexPlanVersionID: &versionA, Status: model.ActiveAgreementStatus, GoverningSince: &h.now,
	}
	h.agreements.agreements[a.ID] = a
	b := a
	b.ID, b.AnnexPlanID, b.AnnexPlanVersionID = model.AgreementID{8}, &planB, &versionB
	b.Status, b.GoverningSince, b.ChangeKind = model.PendingAcceptanceAgreementStatus, nil, model.InitialAgreementChange
	q := h.agreements.Tx(fakeTx{})

	predecessor, err := governingPredecessor(t.Context(), q, b)
	require.NoError(t, err)
	require.Nil(t, predecessor, "existing Plan A never prevents initial Plan B")

	bad := b
	bad.ChangeKind, bad.PredecessorID = model.ReplacementAgreementChange, &a.ID
	_, err = governingPredecessor(t.Context(), q, bad)
	require.Error(t, err, "Plan B cannot replace a Plan A Annex")

	b.Status, b.GoverningSince = model.ActiveAgreementStatus, &h.now
	h.agreements.agreements[b.ID] = b
	replacement := a
	replacement.ID, replacement.GoverningSince = model.AgreementID{9}, nil
	replacement.Status, replacement.ChangeKind, replacement.PredecessorID = model.PendingAcceptanceAgreementStatus, model.ReplacementAgreementChange, &a.ID
	h.agreements.agreements[replacement.ID] = replacement
	activated, err := h.uc.activateAcceptedAgreement(
		t.Context(),
		fakeTx{},
		replacement,
		model.DecisionID{1},
		h.now,
	)
	require.NoError(t, err)
	require.Equal(t, replacement.ID, activated.ID)
	require.NotNil(t, h.agreements.agreements[a.ID].SupersededAt)
	require.Nil(t, h.agreements.agreements[b.ID].SupersededAt, "Plan B remains the governing Annex")
}
