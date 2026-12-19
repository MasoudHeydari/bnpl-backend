package installmentrepaymentuc

import (
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// DefaultPaymentSessionTTL aliases the Core installment repayment payment-session
// TTL so use-case call sites and tests keep a short local name. The authoritative
// definition lives in model.InstallmentRepaymentPaymentSessionTTL.
const DefaultPaymentSessionTTL = model.InstallmentRepaymentPaymentSessionTTL

// UseCase orchestrates installment repayment initiated by the debtor customer
// or, on the debtor's behalf, by an operator of a business partner payer.
type UseCase struct {
	pool                      repo.Pool
	customerProfile           repo.CustomerProfile
	merchantProfile           repo.MerchantProfile
	contract                  repo.Contract
	installment               repo.Installment
	installmentCharge         repo.InstallmentCharge
	paymentAttempt            repo.PaymentAttempt
	outbox                    repo.Outbox
	businessPartnerObligation repo.BusinessPartnerObligation
	paymentAttemptPayer       repo.PaymentAttemptPayer
	checkoutPaymentClient     extcheckoutpayment.Client
	clock                     clock.Clock
	logger                    log.Logger
	observer                  Observer
	auditDestination          string
	idGenerator               identifier.Generator
	paymentReturnURL          string
	paymentSessionTTL         time.Duration
}

// New constructs an installment repayment use case.
func New(
	pool repo.Pool,
	customerProfile repo.CustomerProfile,
	merchantProfile repo.MerchantProfile,
	contractRepo repo.Contract,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	paymentAttempt repo.PaymentAttempt,
	outbox repo.Outbox,
	businessPartnerObligation repo.BusinessPartnerObligation,
	paymentAttemptPayer repo.PaymentAttemptPayer,
	checkoutPaymentClient extcheckoutpayment.Client,
	clk clock.Clock,
	logger log.Logger,
	auditDestination string,
	idGenerator identifier.Generator,
	paymentReturnURL string,
	observer Observer,
) (*UseCase, error) {
	const op = "installmentrepaymentuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if customerProfile == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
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

	if paymentAttempt == nil {
		return nil, fmt.Errorf("%s: payment attempt repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if businessPartnerObligation == nil {
		return nil, fmt.Errorf("%s: business partner obligation repository is required", op)
	}

	if paymentAttemptPayer == nil {
		return nil, fmt.Errorf("%s: payment attempt payer repository is required", op)
	}

	if checkoutPaymentClient == nil {
		return nil, fmt.Errorf("%s: checkout payment client is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if strings.TrimSpace(paymentReturnURL) == "" {
		return nil, fmt.Errorf("%s: payment return url is required", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	return &UseCase{
		pool:                      pool,
		customerProfile:           customerProfile,
		merchantProfile:           merchantProfile,
		contract:                  contractRepo,
		installment:               installment,
		installmentCharge:         installmentCharge,
		paymentAttempt:            paymentAttempt,
		outbox:                    outbox,
		businessPartnerObligation: businessPartnerObligation,
		paymentAttemptPayer:       paymentAttemptPayer,
		checkoutPaymentClient:     checkoutPaymentClient,
		clock:                     clk,
		logger:                    logger,
		observer:                  observer,
		auditDestination:          auditDestination,
		idGenerator:               idGenerator,
		paymentReturnURL:          strings.TrimSpace(paymentReturnURL),
		paymentSessionTTL:         DefaultPaymentSessionTTL,
	}, nil
}
