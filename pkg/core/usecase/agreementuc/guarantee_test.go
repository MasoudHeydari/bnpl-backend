package agreementuc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

type guaranteeFixture struct {
	h         *harness
	accounts  *fakeGuaranteeAccounts
	validator *GuaranteeValidator
	partner   model.BusinessPartnerID
}

func newGuaranteeFixture(t *testing.T) *guaranteeFixture {
	t.Helper()

	h := newHarness(t)
	accounts := &fakeGuaranteeAccounts{}

	validator, err := NewGuaranteeValidator(
		fakePool{},
		h.agreements,
		accounts,
		adapterclock.NewFixed(h.now, time.UTC),
	)
	require.NoError(t, err)

	return &guaranteeFixture{
		h:         h,
		accounts:  accounts,
		validator: validator,
		partner:   model.BusinessPartnerID(uuid.New()),
	}
}

// seedGuarantee stores an agreement directly with the given state.
func (f *guaranteeFixture) seedGuarantee(
	status model.AgreementStatus,
	limit uint64,
	required int,
	accepted int,
	validTo *time.Time,
) model.Agreement {
	sum := strings.Repeat("c", 64)

	agreement := model.Agreement{
		ID:                      model.AgreementID(uuid.New()),
		AgreementType:           model.OrganizationalCreditGuaranteeAgreementType,
		TemplateID:              model.AgreementTemplateID(uuid.New()),
		TemplateVersion:         1,
		PartyType:               model.BusinessPartnerAgreementPartyType,
		BusinessPartnerID:       &f.partner,
		Status:                  status,
		GuaranteedLimitMinor:    limit,
		GuaranteedLimitCurrency: model.IRRCurrency,
		DocumentSHA256:          sum,
		ValidFrom:               ptrTime(f.h.now.Add(-time.Hour)),
		ValidTo:                 validTo,
		RequiredAcceptanceCount: required,
	}
	f.h.agreements.agreements[agreement.ID] = agreement

	for range accepted {
		f.h.agreements.acceptances = append(f.h.agreements.acceptances, model.AgreementAcceptance{
			ID:              model.AgreementAcceptanceID(uuid.New()),
			AgreementID:     agreement.ID,
			SignerSubjectID: model.SubjectID(uuid.New()),
			DocumentSHA256:  sum,
			TemplateVersion: 1,
		})
	}

	return agreement
}

func (f *guaranteeFixture) account(limit uint64, exposure uint64) {
	f.accounts.accounts = append(f.accounts.accounts, model.CreditAccount{
		ID:                  model.CreditAccountID(uuid.New()),
		Currency:            model.IRRCurrency,
		LimitAmountMinor:    limit,
		ExposureAmountMinor: exposure,
		Status:              model.ActiveCreditAccountStatus,
	})
}

func ptrTime(at time.Time) *time.Time { return &at }

func TestGuaranteeValidatorFailsClosedWithoutEffectiveGuarantee(t *testing.T) {
	ctx := context.Background()

	t.Run("no agreement", func(t *testing.T) {
		f := newGuaranteeFixture(t)

		err := f.validator.EnsureActiveGuarantee(ctx, f.partner)
		require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
	})

	t.Run("zero partner", func(t *testing.T) {
		f := newGuaranteeFixture(t)

		err := f.validator.EnsureActiveGuarantee(ctx, model.BusinessPartnerID{})
		require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
	})

	t.Run("pending agreement", func(t *testing.T) {
		f := newGuaranteeFixture(t)
		f.seedGuarantee(model.PendingAcceptanceAgreementStatus, 1000, 1, 1, nil)

		err := f.validator.EnsureActiveGuarantee(ctx, f.partner)
		require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
	})

	t.Run("active but missing acceptances", func(t *testing.T) {
		f := newGuaranteeFixture(t)
		f.seedGuarantee(model.ActiveAgreementStatus, 1000, 2, 1, nil)

		err := f.validator.EnsureActiveGuarantee(ctx, f.partner)
		require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
	})

	t.Run("validity window ended", func(t *testing.T) {
		f := newGuaranteeFixture(t)
		f.seedGuarantee(model.ActiveAgreementStatus, 1000, 1, 1, ptrTime(f.h.now.Add(-time.Minute)))

		err := f.validator.EnsureActiveGuarantee(ctx, f.partner)
		require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
	})

	t.Run("suspended agreement", func(t *testing.T) {
		f := newGuaranteeFixture(t)
		f.seedGuarantee(model.SuspendedAgreementStatus, 1000, 1, 1, nil)

		err := f.validator.EnsureActiveGuarantee(ctx, f.partner)
		require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
	})
}

func TestGuaranteeValidatorCapacity(t *testing.T) {
	ctx := context.Background()
	f := newGuaranteeFixture(t)
	f.seedGuarantee(model.ActiveAgreementStatus, 1_000, 2, 2, nil)
	f.account(300, 100)
	f.account(200, 0)

	require.NoError(t, f.validator.EnsureActiveGuarantee(ctx, f.partner))

	capacity, err := f.validator.AssertCapacity(ctx, f.partner, 500)
	require.NoError(t, err)
	require.Equal(t, uint64(1_000), capacity.GuaranteedLimit)
	require.Equal(t, uint64(500), capacity.Used)
	require.Equal(t, uint64(500), capacity.Remaining)

	_, err = f.validator.AssertCapacity(ctx, f.partner, 501)
	require.ErrorIs(t, err, ErrGuaranteeCapacityExceeded)

	f.account(600, 0)

	err = f.validator.EnsureActiveGuarantee(ctx, f.partner)
	require.ErrorIs(t, err, ErrGuaranteeCapacityExceeded, "over-committed guarantee has no capacity even for zero")
}

func TestGuaranteeValidatorFailsClosedOnAmbiguousGovernance(t *testing.T) {
	ctx := context.Background()
	f := newGuaranteeFixture(t)
	f.seedGuarantee(model.ActiveAgreementStatus, 1_000, 1, 1, nil)
	f.seedGuarantee(model.ActiveAgreementStatus, 400, 1, 1, nil)
	f.account(100, 0)

	_, err := f.validator.Capacity(ctx, f.partner)
	require.ErrorContains(t, err, "ambiguous guarantee governance")
}

func TestNewGuaranteeValidatorValidatesDependencies(t *testing.T) {
	h := newHarness(t)

	_, err := NewGuaranteeValidator(nil, h.agreements, &fakeGuaranteeAccounts{}, h.uc.clock)
	require.Error(t, err)

	_, err = NewGuaranteeValidator(fakePool{}, nil, &fakeGuaranteeAccounts{}, h.uc.clock)
	require.Error(t, err)

	_, err = NewGuaranteeValidator(fakePool{}, h.agreements, nil, h.uc.clock)
	require.Error(t, err)

	_, err = NewGuaranteeValidator(fakePool{}, h.agreements, &fakeGuaranteeAccounts{}, nil)
	require.Error(t, err)
}

func TestNewOwnerCapacityCheckerValidatesDependencies(t *testing.T) {
	fixture := newGuaranteeFixture(t)

	for _, tc := range []struct {
		name        string
		owners      repo.CreditOwner
		memberships repo.BusinessPartnerMembership
		guarantees  *GuaranteeValidator
		want        string
	}{
		{
			name:        "all present",
			owners:      unusedCapacityOwners{},
			memberships: unusedCapacityMemberships{},
			guarantees:  fixture.validator,
		},
		{
			name:        "missing credit owner repository",
			memberships: unusedCapacityMemberships{},
			guarantees:  fixture.validator,
			want:        "credit owner repository is required",
		},
		{
			name:       "missing membership repository",
			owners:     unusedCapacityOwners{},
			guarantees: fixture.validator,
			want:       "business partner membership repository is required",
		},
		{
			name:        "missing guarantee validator",
			owners:      unusedCapacityOwners{},
			memberships: unusedCapacityMemberships{},
			want:        "guarantee validator is required",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker, err := NewOwnerCapacityChecker(tc.owners, tc.memberships, tc.guarantees)
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				require.Nil(t, checker)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, checker)
		})
	}
}

type unusedCapacityOwners struct{ repo.CreditOwner }
type unusedCapacityMemberships struct{ repo.BusinessPartnerMembership }
