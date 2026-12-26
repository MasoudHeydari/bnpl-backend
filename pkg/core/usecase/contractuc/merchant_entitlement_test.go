package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
)

func TestEnsureMerchantEntitlement_PersistsEntitlementAndReceivableWithExternalIDs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(
		2026,
		9,
		21,
		12,
		0,
		0,
		0,
		time.UTC,
	)

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	customerProfile := mock.NewCustomerProfile(t)
	customerCQ := mock.NewCustomerProfileConnQueryer(t)
	merchantProfile := mock.NewMerchantProfile(t)
	merchantCQ := mock.NewMerchantProfileConnQueryer(t)
	contractRepo := mock.NewContract(t)
	contractCQ := mock.NewContractConnQueryer(t)
	contractTx := mock.NewContractTxQueryer(t)
	decisionRepo := mock.NewDecision(t)
	decisionCQ := mock.NewDecisionConnQueryer(t)
	installmentRepo := mock.NewInstallment(t)
	installmentCQ := mock.NewInstallmentConnQueryer(t)
	checkoutClient := mock.NewCheckoutPaymentClient(t)
	checkoutPolicies := mustTestCheckoutRegistry(t)
	policyRef := checkoutcatalog.DefaultRef()

	contractID := model.ContractID(uuid.New())
	decisionID := model.DecisionID(uuid.New())
	customerInternalID := model.CustomerID(uuid.New())
	externalCustomerID := model.ExternalCustomerID(uuid.New())
	merchantProfileID := model.MerchantProfileID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	paymentIntentID := "fc-intent-activation"
	installmentID := model.InstallmentID(uuid.New())

	// purchase=100, financed=80, upfront=20, first principal=20
	// activation cash=40, remaining receivable=60
	contractRow := model.Contract{
		ID:                            contractID,
		CustomerID:                    customerInternalID,
		MerchantProfileID:             merchantProfileID,
		DecisionID:                    decisionID,
		Status:                        model.ActiveContractStatus,
		Currency:                      model.IRRCurrency,
		RequestedAmountMinor:          100,
		ApprovedFinancedAmountMinor:   80,
		UpfrontAmountMinor:            20,
		PayableNowAmountMinor:         40,
		RemainingPrincipalAmountMinor: 60,
		FinancialPaymentIntentID:      &paymentIntentID,
	}

	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	contractRepo.EXPECT().Conn(conn).Return(contractCQ).Once()
	contractCQ.EXPECT().GetByID(ctx, contractID).Return(contractRow, nil).Once()
	decisionRepo.EXPECT().Conn(conn).Return(decisionCQ).Once()
	decisionCQ.EXPECT().GetByID(ctx, decisionID).Return(model.Decision{
		ID:            decisionID,
		PolicyID:      policyRef.ID,
		PolicyVersion: policyRef.Version,
	}, nil).Once()
	customerProfile.EXPECT().Conn(conn).Return(customerCQ).Once()
	customerCQ.EXPECT().GetByID(ctx, customerInternalID).Return(model.CustomerProfile{
		ID:                 customerInternalID,
		ExternalSubjectID:  model.ExternalSubjectID(externalCustomerID.UUID()),
		ExternalCustomerID: externalCustomerID,
	}, nil).Once()
	merchantProfile.EXPECT().Conn(conn).Return(merchantCQ).Once()
	merchantCQ.EXPECT().GetByID(ctx, merchantProfileID).Return(model.MerchantProfile{
		ID:                 merchantProfileID,
		ExternalMerchantID: merchantID,
	}, nil).Once()
	installmentRepo.EXPECT().Conn(conn).Return(installmentCQ).Once()
	installmentCQ.EXPECT().ListByContractID(ctx, contractID).Return([]model.Installment{
		{
			ID:                   installmentID,
			ContractID:           &contractID,
			InstallmentOrder:     1,
			PrincipalAmountMinor: 20,
			TotalAmountMinor:     40,
		},
		{
			ID:                   model.InstallmentID(uuid.New()),
			ContractID:           &contractID,
			InstallmentOrder:     2,
			PrincipalAmountMinor: 20,
		},
	}, nil).Once()

	checkoutClient.EXPECT().ReadSettlementDestination(ctx, merchantID).Return(model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 1, ObservedAt: now}, nil).Once()
	checkoutClient.EXPECT().RecordMerchantEntitlement(ctx, testifymock.MatchedBy(
		func(in extcheckoutpayment.RecordMerchantEntitlementInput) bool {
			return in.ExternalMerchantID == merchantID.String() &&
				in.ExternalCustomerID == externalCustomerID.String() &&
				in.ExternalMerchantID != merchantProfileID.String() &&
				in.ExternalCustomerID != customerInternalID.String() &&
				in.CollectedCashAmountMinor == 40 &&
				in.ReceivableAmountMinor == 60 &&
				in.MerchantPayableAmountMinor == 100 &&
				in.MerchantTransactionFeeAmountMinor == 0 &&
				in.CollectedCashPaymentIntentID == paymentIntentID &&
				in.SourceID == contractID.String()
		},
	)).Return(extcheckoutpayment.RecordMerchantEntitlementResult{
		MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("8018a5e5-cb46-5893-beb2-0a328d7aaede")),
		RecognizedAt:          now,
	}, nil).Once()

	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Times(4)
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		},
	).Times(4)
	contractRepo.EXPECT().Tx(tx).Return(contractTx).Once()
	contractTx.EXPECT().LockByID(ctx, contractID).Return(contractRow, nil).Once()
	contractTx.EXPECT().BindMerchantEntitlementIfAbsent(ctx, contractID, model.ExternalMerchantEntitlementID(uuid.MustParse("8018a5e5-cb46-5893-beb2-0a328d7aaede")), now).
		Return(contractRow, nil).Once()
	contractTx.EXPECT().BindReceivableIfAbsent(ctx, contractID, "8018a5e5-cb46-5893-beb2-0a328d7aaede", now).
		Return(contractRow, nil).Once()

	uc := &UseCase{
		pool:                  pool,
		customerProfile:       customerProfile,
		merchantProfile:       merchantProfile,
		decision:              decisionRepo,
		contract:              contractRepo,
		checkoutPolicies:      checkoutPolicies,
		installment:           installmentRepo,
		checkoutPaymentClient: checkoutClient,
		clock:                 adapterclock.NewFixed(now, time.UTC),
		merchantSettlement:    contractfixture.Settlement{},
		financialExecutions:   newEntitlementExecStore(),
	}

	err := uc.EnsureMerchantEntitlement(ctx, contractID)
	require.NoError(t, err)
}

func TestMerchantFundingRecognitionTimeRequiresAuthoritativeEvidence(t *testing.T) {
	createdAt := time.Date(
		2026,
		time.November,
		21,
		19,
		0,
		0,
		0,
		time.UTC,
	)
	recognizedAt := time.Date(
		2026,
		time.November,
		21,
		20,
		29,
		59,
		0,
		time.UTC,
	)

	require.NoError(t, validateMerchantFundingRecognitionTime(recognizedAt, createdAt))
	require.ErrorContains(t, validateMerchantFundingRecognitionTime(time.Time{}, createdAt), "timestamp is missing")
	require.ErrorContains(t, validateMerchantFundingRecognitionTime(createdAt.Add(-time.Second), createdAt), "predates contract creation")
}

func TestMerchantFundingRecognizedDateSurvivesTehranMonthAndYearBoundary(t *testing.T) {
	location, err := time.LoadLocation("Asia/Tehran")
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		date jalali.Date
		want jalali.Date
	}{
		{name: "Aban_to_Azar", date: jalali.Date{Year: 1405, Month: 8, Day: 30}, want: jalali.Date{Year: 1405, Month: 9, Day: 5}},
		{name: "Esfand_to_Farvardin", date: jalali.Date{Year: 1405, Month: 12, Day: jalali.DaysInMonth(1405, 12)}, want: jalali.Date{Year: 1406, Month: 1, Day: 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			template := time.Date(
				2026,
				time.January,
				1,
				23,
				59,
				59,
				0,
				location,
			)
			recognizedAt := tc.date.ToTime(template, location).UTC()
			receivedAt := recognizedAt.Add(2 * time.Second)

			require.Equal(t, tc.date, jalali.FromTime(recognizedAt.In(location)))
			require.NotEqual(t, tc.date, jalali.FromTime(receivedAt.In(location)))
			require.NoError(t, validateMerchantFundingRecognitionTime(recognizedAt, recognizedAt.Add(-time.Hour)))

			dueAt, err := jalali.SettlementDueAt(recognizedAt.In(location), 1, 5)
			require.NoError(t, err)
			require.Equal(t, tc.want, jalali.FromTime(dueAt.In(location)))

			wrongDue, err := jalali.SettlementDueAt(receivedAt.In(location), 1, 5)
			require.NoError(t, err)
			require.False(t, dueAt.Equal(wrongDue))
		})
	}
}

func TestMerchantFundingRecognitionReplayRejectsDifferentAuthoritativeInstant(t *testing.T) {
	recognizedAt := time.Date(
		2026,
		time.November,
		21,
		20,
		29,
		59,
		0,
		time.UTC,
	)
	entitlementID := model.ExternalMerchantEntitlementID(uuid.MustParse("e8acb726-3b87-5da0-a942-92d6ae7503d4"))
	receivableID := entitlementID.String()
	contract := model.Contract{
		ActivatedAt:                    &recognizedAt,
		FinancialMerchantEntitlementID: &entitlementID,
		FinancialReceivableID:          &receivableID,
	}
	recorded := merchantEntitlementRecord{
		MerchantEntitlementID: entitlementID,
		ReceivableID:          receivableID,
		RecognizedAt:          recognizedAt,
	}

	require.True(t, financialRecognitionMatches(contract, recorded))

	// A later response must not change the original activation across Tehran midnight.
	recorded.RecognizedAt = recognizedAt.Add(2 * time.Second)
	require.False(t, financialRecognitionMatches(contract, recorded))
}

func TestRecordMerchantEntitlement_ActivationPendingCallsFinancialCoreOnceAndDoesNotRetry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fcErr := errors.New("financial core unavailable")

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	customerProfile := mock.NewCustomerProfile(t)
	customerCQ := mock.NewCustomerProfileConnQueryer(t)
	merchantProfile := mock.NewMerchantProfile(t)
	merchantCQ := mock.NewMerchantProfileConnQueryer(t)
	contractRepo := mock.NewContract(t)
	contractCQ := mock.NewContractConnQueryer(t)
	decisionRepo := mock.NewDecision(t)
	decisionCQ := mock.NewDecisionConnQueryer(t)
	installmentRepo := mock.NewInstallment(t)
	installmentCQ := mock.NewInstallmentConnQueryer(t)
	checkoutClient := mock.NewCheckoutPaymentClient(t)
	checkoutPolicies := mustTestCheckoutRegistry(t)
	policyRef := checkoutcatalog.ThreeInstallmentRef()

	contractID := model.ContractID(uuid.New())
	decisionID := model.DecisionID(uuid.New())
	customerInternalID := model.CustomerID(uuid.New())
	externalCustomerID := model.ExternalCustomerID(uuid.New())
	merchantProfileID := model.MerchantProfileID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())

	contractRow := model.Contract{
		ID:                            contractID,
		CustomerID:                    customerInternalID,
		MerchantProfileID:             merchantProfileID,
		DecisionID:                    decisionID,
		Status:                        model.PaymentPendingContractStatus,
		Currency:                      model.IRRCurrency,
		RequestedAmountMinor:          100,
		ApprovedFinancedAmountMinor:   100,
		UpfrontAmountMinor:            0,
		PayableNowAmountMinor:         0,
		RemainingPrincipalAmountMinor: 100,
	}

	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	contractRepo.EXPECT().Conn(conn).Return(contractCQ).Once()
	contractCQ.EXPECT().GetByID(ctx, contractID).Return(contractRow, nil).Once()
	decisionRepo.EXPECT().Conn(conn).Return(decisionCQ).Once()
	decisionCQ.EXPECT().GetByID(ctx, decisionID).Return(model.Decision{
		ID:            decisionID,
		PolicyID:      policyRef.ID,
		PolicyVersion: policyRef.Version,
	}, nil).Once()
	customerProfile.EXPECT().Conn(conn).Return(customerCQ).Once()
	customerCQ.EXPECT().GetByID(ctx, customerInternalID).Return(model.CustomerProfile{
		ID:                 customerInternalID,
		ExternalSubjectID:  model.ExternalSubjectID(externalCustomerID.UUID()),
		ExternalCustomerID: externalCustomerID,
	}, nil).Once()
	merchantProfile.EXPECT().Conn(conn).Return(merchantCQ).Once()
	merchantCQ.EXPECT().GetByID(ctx, merchantProfileID).Return(model.MerchantProfile{
		ID:                 merchantProfileID,
		ExternalMerchantID: merchantID,
	}, nil).Once()
	installmentRepo.EXPECT().Conn(conn).Return(installmentCQ).Once()
	installmentCQ.EXPECT().ListByContractID(ctx, contractID).Return([]model.Installment{
		{
			ID:                   model.InstallmentID(uuid.New()),
			ContractID:           &contractID,
			InstallmentOrder:     1,
			PrincipalAmountMinor: 34,
			TotalAmountMinor:     34,
		},
		{
			ID:                   model.InstallmentID(uuid.New()),
			ContractID:           &contractID,
			InstallmentOrder:     2,
			PrincipalAmountMinor: 33,
			TotalAmountMinor:     33,
		},
		{
			ID:                   model.InstallmentID(uuid.New()),
			ContractID:           &contractID,
			InstallmentOrder:     3,
			PrincipalAmountMinor: 33,
			TotalAmountMinor:     33,
		},
	}, nil).Once()

	checkoutClient.EXPECT().ReadSettlementDestination(ctx, merchantID).Return(model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 1, ObservedAt: time.Unix(1000, 0).UTC()}, nil).Once()
	checkoutClient.EXPECT().RecordMerchantEntitlement(ctx, testifymock.MatchedBy(
		func(in extcheckoutpayment.RecordMerchantEntitlementInput) bool {
			return in.ExternalMerchantID == merchantID.String() &&
				in.ExternalCustomerID == externalCustomerID.String() &&
				in.CollectedCashAmountMinor == 0 &&
				in.ReceivableAmountMinor == 100 &&
				in.MerchantPayableAmountMinor == 100 &&
				in.MerchantTransactionFeeAmountMinor == 0 &&
				in.CollectedCashPaymentIntentID == "" &&
				in.SourceID == contractID.String()
		},
	)).Return(extcheckoutpayment.RecordMerchantEntitlementResult{}, fcErr).Once()

	tx := mock.NewTx(t)
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Times(3)
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		},
	).Times(3)

	uc := &UseCase{
		pool:                  pool,
		customerProfile:       customerProfile,
		merchantProfile:       merchantProfile,
		decision:              decisionRepo,
		contract:              contractRepo,
		checkoutPolicies:      checkoutPolicies,
		installment:           installmentRepo,
		checkoutPaymentClient: checkoutClient,
		merchantSettlement:    contractfixture.Settlement{},
		financialExecutions:   newEntitlementExecStore(),
		clock:                 adapterclock.NewFixed(time.Unix(1000, 0), time.UTC),
	}

	_, err := uc.recordMerchantEntitlement(ctx, contractID, model.PaymentPendingContractStatus)
	require.ErrorIs(t, err, fcErr)
}

func TestPointEntitlementConcurrentActivationReusesBoundRecognition(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	contracts := mock.NewContract(t)
	contractQ := mock.NewContractConnQueryer(t)
	contractID := model.ContractID{1}
	sessionID := model.CheckoutSessionID{2}
	entitlementID := model.ExternalMerchantEntitlementID(uuid.MustParse("81c95ee4-bb7f-572b-b9c5-53efb236dd37"))
	receivableID := entitlementID.String()
	recognizedAt := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	bound := model.Contract{
		ID:                             contractID,
		Status:                         model.ActiveContractStatus,
		ActivatedAt:                    &recognizedAt,
		PointCheckoutSessionID:         &sessionID,
		FinancialMerchantEntitlementID: &entitlementID,
		FinancialReceivableID:          &receivableID,
	}

	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	contracts.EXPECT().Conn(conn).Return(contractQ).Once()
	contractQ.EXPECT().GetByID(ctx, contractID).Return(bound, nil).Once()

	// No provider call: a competing activation already committed the command.
	tx := mock.NewTx(t)
	store := mock.NewFinancialCommandExecutions(t)
	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	conn.EXPECT().Tx(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		},
	).Once()
	id := merchantEntitlementCommandID(contractID)
	input, err := json.Marshal(extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType: financialSourceType, SourceID: contractID.String(), SourceVersion: financialSourceVersion(),
	})
	require.NoError(t, err)
	store.EXPECT().Lock(ctx, tx, id).Return(repo.FinancialCommandExecution{
		ImmutableInput: input,
		CommandID:      id,
		Operation:      merchantEntitlementOperation,
		Status:         repo.FinancialCommandSucceeded,
		Result:         []byte(`{"MerchantEntitlementID":"81c95ee4-bb7f-572b-b9c5-53efb236dd37","RecognizedAt":"2026-12-21T12:00:00Z"}`),
	}, nil).Once()
	uc := &UseCase{pool: pool, contract: contracts, financialExecutions: store}
	got, err := uc.recordMerchantEntitlement(ctx, contractID, model.PaymentPendingContractStatus)
	require.NoError(t, err)
	require.True(t, got.AlreadyBound)
	require.True(t, financialRecognitionMatches(bound, got))
}

func TestValidateMerchantFundingRecognitionTimeRejectsMissingTimestamp(t *testing.T) {
	t.Parallel()

	err := validateMerchantFundingRecognitionTime(time.Time{}, time.Unix(1, 0).UTC())
	require.Error(t, err)
}

func TestRecordPointEntitlementRequiresDurableExecutionStore(t *testing.T) {
	t.Parallel()

	sessionID := model.CheckoutSessionID{2}
	_, err := (&UseCase{}).recordMerchantEntitlementWithFinancialCore(
		t.Context(),
		model.Contract{ID: model.ContractID{1}, PointCheckoutSessionID: &sessionID},
		extcheckoutpayment.RecordMerchantEntitlementInput{SourceID: "contract-1"},
	)
	require.Error(t, err)
}
