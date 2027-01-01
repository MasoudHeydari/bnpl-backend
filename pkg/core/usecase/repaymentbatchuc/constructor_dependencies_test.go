package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func batchConstructorDependencies(t *testing.T) UseCase {
	t.Helper()
	d := UseCase{
		pool: mock.NewPool(t), batches: mock.NewRepaymentBatch(t), financial: mock.NewCollectionPaymentClient(t), executions: mock.NewFinancialCommandExecutions(t),
		customer: mock.NewCustomerProfile(t), installments: mock.NewInstallment(t), contracts: mock.NewContract(t),
		accounts: mock.NewCreditAccount(t), merchants: mock.NewMerchantProfile(t), charges: mock.NewInstallmentCharge(t),
		idGenerator: mock.NewIdentifierGenerator(t), clock: mock.NewClock(t),
		reassessCustomer: func(context.Context, model.CustomerID) error {
			t.Fatal("unexpected collections reassessment")
			return nil
		},
	}

	var err error
	d.applier, err = NewDefaultPostedApplier(
		d.customer,
		d.contracts,
		d.installments,
		d.charges,
		d.accounts,
		mock.NewPaymentAttempt(t),
		d.batches,
		d.idGenerator,
		d.clock,
	)
	require.NoError(t, err)
	return d
}

func constructBatch(d UseCase) (*UseCase, error) {
	return New(
		d.pool,
		d.batches,
		d.financial,
		d.executions,
		d.customer,
		d.installments,
		d.contracts,
		d.accounts,
		d.merchants,
		d.charges,
		d.idGenerator,
		d.applier,
		d.clock,
		d.reassessCustomer,
	)
}

func TestNewRequiresAllLocalBatchDependencies(t *testing.T) {
	cases := []struct {
		name string
		omit func(*UseCase)
	}{
		{"pool", func(u *UseCase) { u.pool = nil }},
		{"repayment batch repository", func(u *UseCase) { u.batches = nil }},
		{"financial collection payment client", func(u *UseCase) { u.financial = nil }},
		{"financial command executions", func(u *UseCase) { u.executions = nil }},
		{"customer profile repository", func(u *UseCase) { u.customer = nil }},
		{"installment repository", func(u *UseCase) { u.installments = nil }},
		{"contract repository", func(u *UseCase) { u.contracts = nil }},
		{"credit account repository", func(u *UseCase) { u.accounts = nil }},
		{"merchant profile repository", func(u *UseCase) { u.merchants = nil }},
		{"installment charge repository", func(u *UseCase) { u.charges = nil }},
		{"id generator", func(u *UseCase) { u.idGenerator = nil }},
		{"posted applier", func(u *UseCase) { u.applier = nil }},
		{"clock", func(u *UseCase) { u.clock = nil }},
		{"collections reassessment", func(u *UseCase) { u.reassessCustomer = nil }},
		{"valid with deferred financial instructions", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := batchConstructorDependencies(t)
			if tc.omit != nil {
				tc.omit(&d)
			}

			u, err := constructBatch(d)
			if tc.omit == nil {
				require.NoError(t, err)
				require.NotNil(t, u)
				require.Nil(t, u.instructions)
				return
			}

			require.ErrorContains(t, err, tc.name)
			require.Nil(t, u)
		})
	}
}

func TestDeferredFinancialInstructionsPreserveReplayAndRejectNewPreparation(t *testing.T) {
	for _, replay := range []bool{false, true} {
		name := "new preparation remains unavailable"
		if replay {
			name = "persisted replay returns the same batch"
		}

		t.Run(name, func(t *testing.T) {
			d := batchConstructorDependencies(t)
			u, err := constructBatch(d)
			require.NoError(t, err)
			ctx := context.Background()
			now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
			owner := model.CreditOwnerID(uuid.New())
			subject := model.ExternalSubjectID(uuid.New())
			profile := model.CustomerProfile{ID: model.CustomerID(uuid.New()), ExternalCustomerID: model.ExternalCustomerID(uuid.New()), CreditOwnerID: owner, Status: model.ActiveCustomerStatus}
			contractID := model.ContractID(uuid.New())
			accountID := model.CreditAccountID(uuid.New())
			merchantID := model.MerchantProfileID(uuid.New())
			entitlement := model.ExternalMerchantEntitlementID(uuid.New())
			installment := model.Installment{ID: model.InstallmentID(uuid.New()), ContractID: &contractID, CustomerID: profile.ID, Currency: model.IRRCurrency, PrincipalAmountMinor: 1000, InstallmentOrder: 1, Status: model.DueInstallmentStatus, DueAt: now}
			key := "same-customer-idempotency-key"

			conn := mock.NewConn(t)
			d.pool.(*mock.Pool).EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
				return handler(ctx, conn)
			}).Once()
			customerQ := mock.NewCustomerProfileConnQueryer(t)
			batchesQ := mock.NewRepaymentBatchQueryer(t)
			installmentsQ := mock.NewInstallmentConnQueryer(t)
			contractsQ := mock.NewContractConnQueryer(t)
			accountsQ := mock.NewCreditAccountConnQueryer(t)
			merchantsQ := mock.NewMerchantProfileConnQueryer(t)
			chargesQ := mock.NewInstallmentChargeConnQueryer(t)
			d.customer.(*mock.CustomerProfile).EXPECT().Conn(conn).Return(customerQ).Once()
			d.batches.(*mock.RepaymentBatch).EXPECT().Conn(conn).Return(batchesQ).Once()
			d.installments.(*mock.Installment).EXPECT().Conn(conn).Return(installmentsQ).Once()
			d.contracts.(*mock.Contract).EXPECT().Conn(conn).Return(contractsQ).Once()
			d.accounts.(*mock.CreditAccount).EXPECT().Conn(conn).Return(accountsQ).Once()
			d.merchants.(*mock.MerchantProfile).EXPECT().Conn(conn).Return(merchantsQ).Once()
			d.charges.(*mock.InstallmentCharge).EXPECT().Conn(conn).Return(chargesQ).Once()
			customerQ.EXPECT().GetByExternalSubjectID(ctx, subject).Return(profile, nil).Once()

			if replay {
				// Previously persisted immutable plan is legitimate input for a
				// replay test, not a newly fabricated successful FC operation.
				share := uuid.New()
				plan := collectionpayment.Plan{
					ID: uuid.New(), CustomerID: profile.ID, ExternalCustomerID: profile.ExternalCustomerID,
					Currency: model.IRRCurrency, TotalMinor: 1000, Description: "existing repayment",
					Items: []collectionpayment.Item{{
						ID: uuid.New(), InstallmentID: installment.ID, ContractID: contractID,
						CreditAccountID: accountID, CreditKind: model.PayInInstallmentsCreditKind,
						MerchantID: model.ExternalMerchantID(uuid.New()), MerchantEntitlementID: entitlement,
						FundingShares: []collectionpayment.FundingShare{{ID: share, Model: collectionpayment.FundingPlatform, Funder: collectionpayment.Party{Type: "platform"}, FinancialRelationshipID: "existing-relationship"}},
						Components: []collectionpayment.Component{{
							ID: uuid.New(), Kind: collectionpayment.PrincipalComponent,
							Assessment: collectionpayment.Assessment{SourceType: "bnpl_installment", SourceID: installment.ID.String(), SourceVersion: 1, PolicyReference: "existing-policy", PolicyVersion: "v1", AssessedAt: now},
							GrossMinor: 1000, NetMinor: 1000,
							Allocations: []collectionpayment.Allocation{{ID: uuid.New(), Purpose: collectionpayment.ReceivableRecoveryPurpose, BeneficiaryType: "merchant", AmountMinor: 1000, RuleReference: "existing-rule", RuleVersion: "v1", EntitlementReference: entitlement.String(), FundingShareID: &share}},
						}},
					}},
				}
				require.NoError(t, plan.Validate())
				snapshot, err := json.Marshal(plan)
				require.NoError(t, err)
				existing := repo.RepaymentBatchRow{ID: plan.ID, CustomerID: plan.CustomerID, ExternalCustomerID: plan.ExternalCustomerID, Currency: plan.Currency, TotalAmountMinor: plan.TotalMinor, Snapshot: snapshot}
				batchesQ.EXPECT().GetByCustomerAndIdempotencyKey(ctx, profile.ID, key).Return(existing, nil).Once()
				actual, err := u.CreateForCustomer(ctx, subject, []model.InstallmentID{installment.ID}, key, "sep", extcollection.ReturnURLs{Success: "https://local.test/success", Failure: "https://local.test/failure", Cancel: "https://local.test/cancel"})
				require.NoError(t, err)
				require.Equal(t, existing, actual)
				return
			}

			batchesQ.EXPECT().GetByCustomerAndIdempotencyKey(ctx, profile.ID, key).Return(repo.RepaymentBatchRow{}, cerr.ResourceNotFound(nil)).Once()
			d.clock.(*mock.Clock).EXPECT().BusinessLocation().Return(time.UTC).Once()
			installmentsQ.EXPECT().ListCollectionsObligationsByCustomerID(ctx, profile.ID).Return([]repo.CollectionsObligation{{Installment: installment}}, nil).Once()
			contractsQ.EXPECT().GetByIDs(ctx, []model.ContractID{contractID}).Return([]model.Contract{{ID: contractID, CustomerID: profile.ID, Currency: model.IRRCurrency, Status: model.ActiveContractStatus, CreditAccountID: accountID, MerchantProfileID: merchantID, FinancialMerchantEntitlementID: &entitlement}}, nil).Once()
			accountsQ.EXPECT().GetByIDs(ctx, []model.CreditAccountID{accountID}).Return([]model.CreditAccount{{ID: accountID, CreditOwnerID: owner, Currency: model.IRRCurrency}}, nil).Once()
			merchantsQ.EXPECT().GetByIDs(ctx, []model.MerchantProfileID{merchantID}).Return([]model.MerchantProfile{{ID: merchantID}}, nil).Once()
			chargesQ.EXPECT().ListByInstallmentIDs(ctx, []model.InstallmentID{installment.ID}).Return(nil, nil).Once()
			actual, err := u.CreateForCustomer(ctx, subject, []model.InstallmentID{installment.ID}, key, "sep", extcollection.ReturnURLs{Success: "https://local.test/success", Failure: "https://local.test/failure", Cancel: "https://local.test/cancel"})
			require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
			require.ErrorContains(t, err, "FC financial provisioning resolver is not configured")
			require.Zero(t, actual)
			// All mocked external calls and Tx/ID allocation remain unexpected,
			// so the test fails if the disabled capability produces side effects.
		})
	}
}
