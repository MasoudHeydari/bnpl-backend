package agreementuc

import (
	"context"
	"time"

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
