package financialcorepaymentresultuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

// UseCase owns inbound Financial Core payment-result processing.
type UseCase struct {
	customerProfile                      repo.CustomerProfile
	reassessCustomer                     func(context.Context, model.CustomerID) error
	pool                                 repo.Pool
	contractUC                           *contractuc.UseCase
	checkoutSessionUC                    checkoutSessionPaymentHook
	checkoutPaymentClient                extcheckoutpayment.Client
	inbox                                repo.Inbox
	outbox                               repo.Outbox
	paymentAttempt                       repo.PaymentAttempt
	contract                             repo.Contract
	installment                          repo.Installment
	installmentCharge                    repo.InstallmentCharge
	creditAccount                        repo.CreditAccount
	idGenerator                          identifier.Generator
	fingerprintHasher                    fingerprint.Hasher
	paymentApplicationResultsDestination string
	auditDestination                     string
	clock                                clock.Clock
	paymentResultProcessingGracePeriod   time.Duration
	businessMetrics                      coremetrics.BusinessMetrics
	observer                             Observer
}

// New constructs a Financial Core payment-result use case.
func New(
	pool repo.Pool,
	contractUC *contractuc.UseCase,
	checkoutSessionUC checkoutSessionPaymentHook,
	checkoutPaymentClient extcheckoutpayment.Client,
	inbox repo.Inbox,
	outbox repo.Outbox,
	paymentAttempt repo.PaymentAttempt,
	contractRepo repo.Contract,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	creditAccount repo.CreditAccount,
	idGenerator identifier.Generator,
	fingerprintHasher fingerprint.Hasher,
	paymentApplicationResultsDestination string,
	auditDestination string,
	clk clock.Clock,
	paymentResultProcessingGracePeriod time.Duration,
	businessMetrics coremetrics.BusinessMetrics,
	observer Observer,
) (*UseCase, error) {
	const op = "financialcorepaymentresultuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if inbox == nil {
		return nil, fmt.Errorf("%s: inbox repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if paymentAttempt == nil {
		return nil, fmt.Errorf("%s: payment attempt repository is required", op)
	}

	if contractRepo == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if installmentCharge == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if creditAccount == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if contractUC == nil {
		return nil, fmt.Errorf("%s: contract use case is required", op)
	}

	if checkoutSessionUC == nil {
		return nil, fmt.Errorf("%s: checkout session use case is required", op)
	}

	if checkoutPaymentClient == nil {
		return nil, fmt.Errorf("%s: checkout payment client is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint generator is required", op)
	}

	if paymentApplicationResultsDestination == "" {
		return nil, fmt.Errorf("%s: payment application results destination is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if paymentResultProcessingGracePeriod < 0 {
		return nil, fmt.Errorf("%s: payment result processing grace period must not be negative", op)
	}

	if paymentResultProcessingGracePeriod > model.MaxPaymentResultProcessingGracePeriod {
		return nil, fmt.Errorf(
			"%s: payment result processing grace period must not exceed %s", op, model.MaxPaymentResultProcessingGracePeriod,
		)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	return &UseCase{
		pool:                                 pool,
		contractUC:                           contractUC,
		checkoutSessionUC:                    checkoutSessionUC,
		checkoutPaymentClient:                checkoutPaymentClient,
		inbox:                                inbox,
		outbox:                               outbox,
		paymentAttempt:                       paymentAttempt,
		contract:                             contractRepo,
		installment:                          installment,
		installmentCharge:                    installmentCharge,
		creditAccount:                        creditAccount,
		idGenerator:                          idGenerator,
		fingerprintHasher:                    fingerprintHasher,
		paymentApplicationResultsDestination: paymentApplicationResultsDestination,
		auditDestination:                     auditDestination,
		clock:                                clk,
		paymentResultProcessingGracePeriod:   paymentResultProcessingGracePeriod,
		businessMetrics:                      businessMetrics,
		observer:                             observer,
	}, nil
}

// ValidateCollectionsCoordination checks startup wiring before the inbound
// consumers start. Narrow isolated tests may construct the standalone use
// case without exercising Collections coordination.
func (uc *UseCase) ValidateCollectionsCoordination() error {
	const op = "financialcorepaymentresultuc.ValidateCollectionsCoordination"

	if uc == nil || uc.customerProfile == nil {
		return fmt.Errorf("%s: customer profile repository is required", op)
	}

	if uc.reassessCustomer == nil {
		return fmt.Errorf("%s: collections reassessment is required", op)
	}

	return nil
}
