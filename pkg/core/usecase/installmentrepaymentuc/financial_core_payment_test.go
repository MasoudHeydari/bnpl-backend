package installmentrepaymentuc

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type installmentExpiryLogRecord struct {
	level string
	msg   string
	args  []any
}

type installmentExpiryRecordingLogger struct {
	mu      *sync.Mutex
	records *[]installmentExpiryLogRecord
	attrs   []any
}

func newInstallmentExpiryRecordingLogger() *installmentExpiryRecordingLogger {
	return &installmentExpiryRecordingLogger{
		mu:      &sync.Mutex{},
		records: &[]installmentExpiryLogRecord{},
	}
}

func (l *installmentExpiryRecordingLogger) With(args ...any) corelog.Logger {
	attrs := append(append([]any{}, l.attrs...), args...)
	return &installmentExpiryRecordingLogger{mu: l.mu, records: l.records, attrs: attrs}
}

func (l *installmentExpiryRecordingLogger) WithContext(context.Context) corelog.Logger {
	return l
}

func (l *installmentExpiryRecordingLogger) Debug(event corelog.Event, fields ...corelog.Field) {
	l.recordLog("debug", event, fields...)
}

func (l *installmentExpiryRecordingLogger) Info(event corelog.Event, fields ...corelog.Field) {
	l.recordLog("info", event, fields...)
}

func (l *installmentExpiryRecordingLogger) Warn(event corelog.Event, fields ...corelog.Field) {
	l.recordLog("warn", event, fields...)
}

func (l *installmentExpiryRecordingLogger) Error(event corelog.Event, fields ...corelog.Field) {
	l.recordLog("error", event, fields...)
}

func (l *installmentExpiryRecordingLogger) recordLog(level string, event corelog.Event, fields ...corelog.Field) {
	l.mu.Lock()
	defer l.mu.Unlock()

	msg := ""
	attrs := append([]any{}, l.attrs...)
	if event != nil {
		msg = event.Message()
	}

	for _, f := range fields {
		if f == nil {
			continue
		}

		attrs = append(attrs, f.Key(), f.Value())
	}

	*l.records = append(*l.records, installmentExpiryLogRecord{level: level, msg: msg, args: attrs})
}

func (l *installmentExpiryRecordingLogger) warnCount(msg string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	count := 0
	for _, record := range *l.records {
		if record.level == "warn" && record.msg == msg {
			count++
		}
	}

	return count
}

func TestEnsureFinancialCoreInstallmentPayment_SendsAggregateUsingExistingReceivableAndExternalIDs(t *testing.T) {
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
	installmentRepo := mock.NewInstallment(t)
	installmentCQ := mock.NewInstallmentConnQueryer(t)
	paymentAttemptRepo := mock.NewPaymentAttempt(t)
	paymentAttemptTx := mock.NewPaymentAttemptTxQueryer(t)
	checkoutClient := mock.NewCheckoutPaymentClient(t)
	idGenerator := mock.NewIdentifierGenerator(t)

	customerInternalID := model.CustomerID(uuid.New())
	externalSubjectID := model.ExternalSubjectID(uuid.New())
	merchantProfileID := model.MerchantProfileID(uuid.New())
	merchantID := model.ExternalMerchantID(uuid.New())
	contractID := model.ContractID(uuid.New())
	installmentID := model.InstallmentID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	entitlementID := model.ExternalMerchantEntitlementID(uuid.MustParse("a50ce4d0-a75c-569b-ae39-40a2fc954a5e"))
	tenantID := "tenant-1"
	contextID := "context-1"
	returnURL := "https://bnpl.example/return"
	// Overdue installment remains payable; DueAt must not drive gateway session expiry.
	dueAt := now.Add(-48 * time.Hour)

	attemptCreatedAt := now.Add(-2 * time.Minute)
	expectedExpiresAt := attemptCreatedAt.Add(DefaultPaymentSessionTTL)
	attempt := model.PaymentAttempt{
		ID:                 attemptID,
		ContractID:         contractID,
		InstallmentID:      installmentID,
		Purpose:            model.InstallmentRepaymentFinancialCorePaymentPurpose,
		State:              model.CreatedPaymentAttemptState,
		AmountMinor:        20,
		Currency:           model.IRRCurrency,
		Channel:            model.GatewayPaymentChannel,
		IdempotencyKey:     "idem-1",
		RequestFingerprint: "fp-1",
		TenantID:           &tenantID,
		ContextID:          &contextID,
		SuccessReturnURL:   &returnURL,
		FailureReturnURL:   &returnURL,
		CancelReturnURL:    &returnURL,
		CreatedAt:          attemptCreatedAt,
	}

	attempt.Items = []model.PaymentAttemptItem{
		{ItemType: model.PrincipalPaymentAttemptItemType, SourceID: installmentID.UUID(), AmountMinor: 15, Effect: model.DebitPaymentAttemptItemEffect},
		{ItemType: model.ChargePaymentAttemptItemType, SourceID: uuid.New(), AmountMinor: 8, Effect: model.DebitPaymentAttemptItemEffect},
		{ItemType: model.ChargePaymentAttemptItemType, SourceID: uuid.New(), AmountMinor: 3, Effect: model.CreditPaymentAttemptItemEffect},
	}

	// Load contract/parties/installment (read-only Conn).
	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	contractRepo.EXPECT().Conn(conn).Return(contractCQ).Once()
	contractCQ.EXPECT().GetByID(ctx, contractID).Return(model.Contract{
		ID:                             contractID,
		CustomerID:                     customerInternalID,
		MerchantProfileID:              merchantProfileID,
		Status:                         model.ActiveContractStatus,
		Currency:                       model.IRRCurrency,
		FinancialMerchantEntitlementID: &entitlementID,
	}, nil).Once()
	customerProfile.EXPECT().Conn(conn).Return(customerCQ).Once()
	customerCQ.EXPECT().GetByExternalSubjectID(ctx, externalSubjectID).Return(model.CustomerProfile{
		ID:                 customerInternalID,
		ExternalSubjectID:  externalSubjectID,
		ExternalCustomerID: model.ExternalCustomerID(externalSubjectID.UUID()),
	}, nil).Once()
	merchantProfile.EXPECT().Conn(conn).Return(merchantCQ).Once()
	merchantCQ.EXPECT().GetByID(ctx, merchantProfileID).Return(model.MerchantProfile{
		ID:                 merchantProfileID,
		ExternalMerchantID: merchantID,
	}, nil).Once()
	installmentRepo.EXPECT().Conn(conn).Return(installmentCQ).Once()
	installmentCQ.EXPECT().GetByID(ctx, installmentID).Return(model.Installment{
		ID:                   installmentID,
		ContractID:           &contractID,
		PrincipalAmountMinor: 15,
		DueAt:                dueAt,
	}, nil).Once()

	checkoutClient.EXPECT().PrepareCollectionObligation(ctx, testifymock.MatchedBy(
		func(in extcheckoutpayment.PrepareCollectionObligationInput) bool {
			return in.Application == extcheckoutpayment.ExistingReceivableCollectionApplication &&
				in.MerchantEntitlementID == entitlementID &&
				in.AmountMinor == 20 &&
				in.ExternalMerchantID == merchantID.String() &&
				in.ExternalCustomerID == externalSubjectID.String() &&
				in.ExternalMerchantID != merchantProfileID.String() &&
				in.ExternalCustomerID != customerInternalID.String()
		},
	)).Return(extcheckoutpayment.PrepareCollectionObligationResult{
		CollectionObligationID: "fc-obligation-1",
		OutstandingAmountMinor: 20,
		Currency:               "IRR",
		PaymentRecipientType:   "platform",
		PaymentRecipientID:     "",
	}, nil).Once()

	// Persist collection obligation.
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
	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptTx).Once()
	bound := attempt
	obligationID := "fc-obligation-1"
	bound.FinancialCollectionObligationID = &obligationID
	paymentAttemptTx.EXPECT().BindCollectionObligationIfAbsent(ctx, attemptID, obligationID, now).
		Return(bound, nil).Once()

	// Reserve CreateCheckoutPayment attempt against the per-key sync budget.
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
	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptTx).Once()
	paymentAttemptTx.EXPECT().LockByID(ctx, attemptID).Return(bound, nil).Once()
	reserved := bound
	reserved.FinancialSessionCreateAttemptCount = 1
	paymentAttemptTx.EXPECT().IncrementFinancialSessionCreateAttemptCount(
		ctx,
		attemptID,
		model.MaxFinancialSessionCreateAttempts,
		now,
	).Return(reserved, nil).Once()

	checkoutClient.EXPECT().CreateCheckoutPayment(ctx, testifymock.MatchedBy(
		func(in extcheckoutpayment.CreateCheckoutPaymentInput) bool {
			return in.CollectionObligationID == obligationID &&
				in.PayerType == "customer" &&
				in.PayerID == externalSubjectID.String() &&
				in.PayeeType == "platform" &&
				in.PayeeID == "" &&
				in.AmountMinor == 20 &&
				in.ExpiresAt.UTC().Equal(expectedExpiresAt.UTC()) &&
				!in.ExpiresAt.Equal(dueAt)
		},
	)).Return(extcheckoutpayment.CreateCheckoutPaymentResult{
		PaymentIntentID:  "fc-intent-1",
		PaymentSessionID: "fc-session-1",
		Status:           extcheckoutpayment.RequiresActionPaymentStatus,
		AmountMinor:      20,
		Currency:         "IRR",
		PaymentLink:      "https://pay.example/1",
		ExpiresAt:        expectedExpiresAt.Add(time.Minute), // later than requested → warning only
	}, nil).Once()

	// Mark submitted.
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
	paymentAttemptRepo.EXPECT().Tx(tx).Return(paymentAttemptTx).Once()
	submitted := reserved
	submitted.State = model.SubmittedPaymentAttemptState
	fcExpiresAt := expectedExpiresAt.Add(time.Minute)
	paymentAttemptTx.EXPECT().MarkSubmitted(
		ctx,
		attemptID,
		"fc-intent-1",
		"fc-session-1",
		testifymock.Anything,
		testifymock.MatchedBy(func(v *time.Time) bool {
			return v != nil && v.UTC().Equal(fcExpiresAt.UTC())
		}),
		now,
		now,
	).Return(submitted, nil).Once()

	logger := newInstallmentExpiryRecordingLogger()
	uc, err := New(
		pool,
		customerProfile,
		merchantProfile,
		contractRepo,
		installmentRepo,
		mock.NewInstallmentCharge(t),
		paymentAttemptRepo,
		mock.NewOutbox(t),
		mock.NewBusinessPartnerObligation(t),
		mock.NewPaymentAttemptPayer(t),
		checkoutClient,
		adapterclock.NewFixed(now, time.UTC),
		logger,
		"bnpl.audit.events.v1",
		idGenerator,
		returnURL,
		newTestObserver(t),
	)
	require.NoError(t, err)

	out, err := uc.ensureFinancialCoreInstallmentPayment(ctx, attempt, CreatePaymentAttemptInput{
		ExternalSubjectID: externalSubjectID,
		TenantID:          model.TenantID(uuid.MustParse("00000000-0000-4000-8000-0000000000aa")),
		ContextID:         model.ContextID(uuid.MustParse("00000000-0000-4000-8000-0000000000bb")),
	})
	require.NoError(t, err)
	require.Equal(t, model.SubmittedPaymentAttemptState, out.State)
	require.NotNil(t, out.FinancialCollectionObligationID)
	require.Equal(t, obligationID, *out.FinancialCollectionObligationID)
	require.Equal(t, 1, logger.warnCount(extcheckoutpayment.LatePaymentSessionExpiryWarning))
}

func TestEnsureFinancialCoreInstallmentPayment_RejectsMissingReceivable(t *testing.T) {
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
	contractRepo := mock.NewContract(t)
	contractCQ := mock.NewContractConnQueryer(t)

	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	contractRepo.EXPECT().Conn(conn).Return(contractCQ).Once()
	contractCQ.EXPECT().GetByID(ctx, testifymock.Anything).Return(model.Contract{
		ID:     model.ContractID(uuid.New()),
		Status: model.ActiveContractStatus,
	}, nil).Once()

	uc, err := New(
		pool,
		mock.NewCustomerProfile(t),
		mock.NewMerchantProfile(t),
		contractRepo,
		mock.NewInstallment(t),
		mock.NewInstallmentCharge(t),
		mock.NewPaymentAttempt(t),
		mock.NewOutbox(t),
		mock.NewBusinessPartnerObligation(t),
		mock.NewPaymentAttemptPayer(t),
		mock.NewCheckoutPaymentClient(t),
		adapterclock.NewFixed(now, time.UTC),
		lognoop.New(),
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		"https://bnpl.example/return",
		newTestObserver(t),
	)
	require.NoError(t, err)

	tenantID := "t"
	contextID := "c"
	returnURL := "https://bnpl.example/return"
	_, err = uc.ensureFinancialCoreInstallmentPayment(ctx, model.PaymentAttempt{
		ID:               model.PaymentAttemptID(uuid.New()),
		ContractID:       model.ContractID(uuid.New()),
		InstallmentID:    model.InstallmentID(uuid.New()),
		State:            model.CreatedPaymentAttemptState,
		AmountMinor:      20,
		Currency:         model.IRRCurrency,
		TenantID:         &tenantID,
		ContextID:        &contextID,
		SuccessReturnURL: &returnURL,
		FailureReturnURL: &returnURL,
		CancelReturnURL:  &returnURL,
	}, CreatePaymentAttemptInput{
		ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
	})
	require.Error(t, err)
}

func TestEnsureFinancialCoreInstallmentPayment_RejectsChargesAgainstPrincipalReceivable(t *testing.T) {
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
	customerProfile := mock.NewCustomerProfile(t)
	customerCQ := mock.NewCustomerProfileConnQueryer(t)
	merchantProfile := mock.NewMerchantProfile(t)
	merchantCQ := mock.NewMerchantProfileConnQueryer(t)
	contractRepo := mock.NewContract(t)
	contractCQ := mock.NewContractConnQueryer(t)
	installmentRepo := mock.NewInstallment(t)
	installmentCQ := mock.NewInstallmentConnQueryer(t)

	customerInternalID := model.CustomerID(uuid.New())
	externalSubjectID := model.ExternalSubjectID(uuid.New())
	merchantProfileID := model.MerchantProfileID(uuid.New())
	contractID := model.ContractID(uuid.New())
	installmentID := model.InstallmentID(uuid.New())
	entitlementID := model.ExternalMerchantEntitlementID(uuid.MustParse("a50ce4d0-a75c-569b-ae39-40a2fc954a5e"))
	tenantID := "tenant-1"
	contextID := "context-1"
	returnURL := "https://bnpl.example/return"

	pool.EXPECT().Conn(ctx, testifymock.Anything).RunAndReturn(
		func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		},
	).Once()
	contractRepo.EXPECT().Conn(conn).Return(contractCQ).Once()
	contractCQ.EXPECT().GetByID(ctx, contractID).Return(model.Contract{
		ID:                             contractID,
		CustomerID:                     customerInternalID,
		MerchantProfileID:              merchantProfileID,
		Status:                         model.ActiveContractStatus,
		FinancialMerchantEntitlementID: &entitlementID,
	}, nil).Once()
	customerProfile.EXPECT().Conn(conn).Return(customerCQ).Once()
	customerCQ.EXPECT().GetByExternalSubjectID(ctx, externalSubjectID).Return(model.CustomerProfile{
		ID:                 customerInternalID,
		ExternalSubjectID:  externalSubjectID,
		ExternalCustomerID: model.ExternalCustomerID(externalSubjectID.UUID()),
	}, nil).Once()
	merchantProfile.EXPECT().Conn(conn).Return(merchantCQ).Once()
	merchantCQ.EXPECT().GetByID(ctx, merchantProfileID).Return(model.MerchantProfile{
		ID:                 merchantProfileID,
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
	}, nil).Once()
	installmentRepo.EXPECT().Conn(conn).Return(installmentCQ).Once()
	installmentCQ.EXPECT().GetByID(ctx, installmentID).Return(model.Installment{
		ID:                   installmentID,
		ContractID:           &contractID,
		PrincipalAmountMinor: 20, // principal only
		DueAt:                now,
	}, nil).Once()

	uc, err := New(
		pool,
		customerProfile,
		merchantProfile,
		contractRepo,
		installmentRepo,
		mock.NewInstallmentCharge(t),
		mock.NewPaymentAttempt(t),
		mock.NewOutbox(t),
		mock.NewBusinessPartnerObligation(t),
		mock.NewPaymentAttemptPayer(t),
		mock.NewCheckoutPaymentClient(t),
		adapterclock.NewFixed(now, time.UTC),
		lognoop.New(),
		"bnpl.audit.events.v1",
		mock.NewIdentifierGenerator(t),
		returnURL,
		newTestObserver(t),
	)
	require.NoError(t, err)

	_, err = uc.ensureFinancialCoreInstallmentPayment(ctx, model.PaymentAttempt{
		ID:               model.PaymentAttemptID(uuid.New()),
		ContractID:       contractID,
		InstallmentID:    installmentID,
		State:            model.CreatedPaymentAttemptState,
		AmountMinor:      22, // principal 20 + late fee 2 — not allowed against principal receivable
		Currency:         model.IRRCurrency,
		TenantID:         &tenantID,
		ContextID:        &contextID,
		SuccessReturnURL: &returnURL,
		FailureReturnURL: &returnURL,
		CancelReturnURL:  &returnURL,
	}, CreatePaymentAttemptInput{ExternalSubjectID: externalSubjectID})
	require.Error(t, err)
}
