package financialcorepaymentreconciliationuc

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

// UseCase owns inbound Financial Core installment payment reconciliation results.
type UseCase struct {
	pool                                      repo.Pool
	paymentResult                             *financialcorepaymentresultuc.UseCase
	inbox                                     repo.Inbox
	outbox                                    repo.Outbox
	paymentAttempt                            repo.PaymentAttempt
	contract                                  repo.Contract
	installment                               repo.Installment
	installmentCharge                         repo.InstallmentCharge
	creditAccount                             repo.CreditAccount
	fingerprintHasher                         fingerprint.Hasher
	idGenerator                               identifier.Generator
	reconciliationAcknowledgementsDestination string
	auditDestination                          string
	retryBaseDelay                            time.Duration
	retryMaxDelay                             time.Duration
	clock                                     clock.Clock
	logger                                    log.Logger
	observer                                  Observer
}

// New constructs a Financial Core payment reconciliation result use case.
func New(
	pool repo.Pool,
	paymentResult *financialcorepaymentresultuc.UseCase,
	inbox repo.Inbox,
	outbox repo.Outbox,
	paymentAttempt repo.PaymentAttempt,
	contractRepo repo.Contract,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	creditAccount repo.CreditAccount,
	fingerprintHasher fingerprint.Hasher,
	idGenerator identifier.Generator,
	installmentPaymentReconciliationAcknowledgement string,
	auditDestination string,
	retryBaseDelay time.Duration,
	retryMaxDelay time.Duration,
	clk clock.Clock,
	logger log.Logger,
	observer Observer,
) (*UseCase, error) {
	const op = "financialcorepaymentreconciliationuc.New"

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

	if paymentResult == nil {
		return nil, fmt.Errorf("%s: payment result use case is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint generator is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if installmentPaymentReconciliationAcknowledgement == "" {
		return nil, fmt.Errorf("%s: reconciliation acknowledgements destination is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if retryBaseDelay <= 0 {
		return nil, fmt.Errorf("%s: retry base delay must be positive", op)
	}

	if retryMaxDelay < retryBaseDelay {
		return nil, fmt.Errorf("%s: retry max delay must be greater than or equal to retry base delay", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	return &UseCase{
		pool:              pool,
		paymentResult:     paymentResult,
		inbox:             inbox,
		outbox:            outbox,
		paymentAttempt:    paymentAttempt,
		contract:          contractRepo,
		installment:       installment,
		installmentCharge: installmentCharge,
		creditAccount:     creditAccount,
		fingerprintHasher: fingerprintHasher,
		idGenerator:       idGenerator,
		reconciliationAcknowledgementsDestination: installmentPaymentReconciliationAcknowledgement,
		auditDestination: auditDestination,
		retryBaseDelay:   retryBaseDelay,
		retryMaxDelay:    retryMaxDelay,
		clock:            clk,
		logger:           logger,
		observer:         observer,
	}, nil
}
