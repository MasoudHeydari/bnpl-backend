package jobs

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/customercredituc"

	checkoutsessionjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/checkoutsession"
	collectionsjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/collections"
	contractjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/contract"
	installmentjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/installment"
	merchantpaymentlinkjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/merchantpaymentlink"
	merchantsettlementjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/merchantsettlement"
	merchantterminaljob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/merchantterminal"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/outbox"
	paymentattemptjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/paymentattempt"
	repaymentreminderjob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/repaymentreminder"
	runtimejob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/runtime"
	sagajob "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/task/jobs/saga"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	coretask "github.com/parstis/bnpl-backend/pkg/core/task"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/collectionsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentlifecycleuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantreferenceuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantterminaluc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/outboxpublisheruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptexpirationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentreminderuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/sagaexecutoruc"
)

// Registry resolves task handlers to executable jobs.
type Registry struct {
	onboardingContinuation         coretask.Job
	logger                         corelog.Logger
	outboxpublisheruc              *outboxpublisheruc.UseCase
	installmentlifecycleuc         *installmentlifecycleuc.UseCase
	contractuc                     *contractuc.UseCase
	checkoutsessionuc              *checkoutsessionuc.UseCase
	paymentattemptreconciliationuc *paymentattemptreconciliationuc.UseCase
	paymentattemptexpirationuc     *paymentattemptexpirationuc.UseCase
	sagaexecutoruc                 *sagaexecutoruc.UseCase
	merchantterminaluc             *merchantterminaluc.UseCase
	merchantpaymentlinkuc          *merchantpaymentlinkuc.UseCase
	merchantReference              *merchantreferenceuc.UseCase
	repaymentreminderuc            *repaymentreminderuc.UseCase
	collectionsuc                  *collectionsuc.UseCase
	repaymentBatchUC               *repaymentbatchuc.UseCase
	creditRequests                 *customercredituc.UseCase
	traceProvider                  trace.Provider
	merchantSettlement             *merchantsettlementuc.UseCase
	merchantSettlementTrace        trace.Provider
	settlementLifecycle            *merchantsettlementuc.SettlementLifecycle
}

// NewRegistry creates a task job registry.
func NewRegistry(
	logger corelog.Logger,
	outboxpublisheruc *outboxpublisheruc.UseCase,
	installmentlifecycleuc *installmentlifecycleuc.UseCase,
	contractuc *contractuc.UseCase,
	checkoutsessionuc *checkoutsessionuc.UseCase,
	paymentattemptreconciliationuc *paymentattemptreconciliationuc.UseCase,
	paymentattemptexpirationuc *paymentattemptexpirationuc.UseCase,
	sagaexecutoruc *sagaexecutoruc.UseCase,
	merchantterminaluc *merchantterminaluc.UseCase,
	repaymentreminderuc *repaymentreminderuc.UseCase,
	collectionsuc *collectionsuc.UseCase,
) Registry {
	return Registry{
		logger:                         logger,
		outboxpublisheruc:              outboxpublisheruc,
		installmentlifecycleuc:         installmentlifecycleuc,
		contractuc:                     contractuc,
		checkoutsessionuc:              checkoutsessionuc,
		paymentattemptreconciliationuc: paymentattemptreconciliationuc,
		paymentattemptexpirationuc:     paymentattemptexpirationuc,
		sagaexecutoruc:                 sagaexecutoruc,
		merchantterminaluc:             merchantterminaluc,
		repaymentreminderuc:            repaymentreminderuc,
		collectionsuc:                  collectionsuc,
	}
}

// WithRepaymentBatch installs the optional FC-v2 reconciliation job while
// preserving the original registry constructor used by legacy tests.
func (r Registry) WithRepaymentBatch(uc *repaymentbatchuc.UseCase) Registry {
	r.repaymentBatchUC = uc
	return r
}

// WithCreditRequests installs durable credit request processing.
func (r Registry) WithCreditRequests(uc *customercredituc.UseCase, provider trace.Provider) Registry {
	r.creditRequests = uc
	r.traceProvider = provider
	return r
}

// WithMerchantSettlement installs merchant settlement execution.
func (r Registry) WithMerchantSettlement(uc *merchantsettlementuc.UseCase, lifecycle *merchantsettlementuc.SettlementLifecycle, provider trace.Provider) Registry {
	r.merchantSettlement = uc
	r.settlementLifecycle = lifecycle
	r.merchantSettlementTrace = provider
	return r
}

// WithMerchantReference installs independent reference reconciliation.
func (r Registry) WithMerchantReference(uc *merchantreferenceuc.UseCase) Registry {
	r.merchantReference = uc
	return r
}

// WithMerchantPaymentLink installs payment-link expiry maintenance.
func (r Registry) WithMerchantPaymentLink(uc *merchantpaymentlinkuc.UseCase) Registry {
	r.merchantpaymentlinkuc = uc
	return r
}

// WithMerchantOnboardingContinuation installs the durable acceptance worker.
func (r Registry) WithMerchantOnboardingContinuation(job coretask.Job) Registry {
	r.onboardingContinuation = job
	return r
}

// Resolve resolves a configured handler to an executable job.
func (r Registry) Resolve(handler string) (coretask.Job, error) {
	const op = "jobs.Registry.Resolve"

	switch handler {
	case "merchant_onboarding_continuation":
		if r.onboardingContinuation == nil {
			return nil, fmt.Errorf("%s: merchant onboarding continuation is unavailable", op)
		}

		return r.onboardingContinuation, nil

	case "runtime_goroutine_metrics":
		return runtimejob.GoroutineMetrics(r.logger), nil

	case "outbox_publisher":
		return outbox.Publisher(r.outboxpublisheruc), nil

	case "installment_offer_expiry":
		return installmentjob.Expiry(r.logger, r.installmentlifecycleuc), nil

	case "contract_payment_pending_expiry":
		return contractjob.PaymentPendingExpiry(r.logger, r.contractuc, r.checkoutsessionuc), nil

	case "checkout_session_expiry":
		return checkoutsessionjob.Expiry(r.logger, r.checkoutsessionuc), nil

	case "checkout_session_confirming_recovery":
		return checkoutsessionjob.RecoverConfirming(r.logger, r.checkoutsessionuc), nil

	case "checkout_verification_expiry":
		return checkoutsessionjob.VerificationExpiry(r.logger, r.checkoutsessionuc), nil

	case "saga_executor":
		return sagajob.Executor(r.logger, r.sagaexecutoruc), nil

	case "installment_mark_due":
		return installmentjob.MarkDue(r.logger, r.installmentlifecycleuc), nil

	case "installment_mark_overdue":
		return installmentjob.MarkOverdue(r.logger, r.installmentlifecycleuc), nil

	case "installment_assess_late_fees":
		return installmentjob.AssessLateFees(r.logger, r.installmentlifecycleuc), nil

	case "payment_attempt_reconciliation":
		return paymentattemptjob.Reconciliation(r.paymentattemptreconciliationuc), nil

	case "credit_request_processing":
		if r.creditRequests == nil || r.traceProvider == nil {
			return nil, fmt.Errorf("%s: credit request processing is not configured", op)
		}
		return func(ctx context.Context) error {
			return r.creditRequests.ProcessDueCreditRequests(trace.EnsureIdentifiers(ctx, r.traceProvider), 100)
		}, nil
	case "repayment_batch_reconciliation":
		if r.repaymentBatchUC == nil {
			return nil, fmt.Errorf("%s: repayment batch reconciliation is not configured", op)
		}

		return func(ctx context.Context) error { return r.repaymentBatchUC.ReconcileDue(ctx, 100) }, nil

	case "payment_attempt_expiration":
		if r.paymentattemptexpirationuc == nil {
			return nil, fmt.Errorf("%s: payment attempt expiration use case is not configured", op)
		}

		return paymentattemptjob.Expiration(r.paymentattemptexpirationuc), nil

	case "merchant_reference_reconciliation":
		if r.merchantReference == nil {
			return nil, fmt.Errorf("%s: merchant reference use case is not configured", op)
		}

		return r.merchantReference.ReconcileDue, nil

	case "merchant_terminal_issuance_scrub":
		return merchantterminaljob.IssuanceDeliveryCleanup(r.logger, r.merchantterminaluc), nil

	case "merchant_payment_link_expiry":
		if r.merchantpaymentlinkuc == nil {
			return nil, fmt.Errorf("%s: merchant payment link use case is not configured", op)
		}

		return merchantpaymentlinkjob.ExpireDue(r.logger, r.merchantpaymentlinkuc), nil

	case "repayment_reminder_dispatch":
		if r.repaymentreminderuc == nil {
			return nil, fmt.Errorf("%s: repayment reminder use case is not configured", op)
		}

		return repaymentreminderjob.Dispatch(r.logger, r.repaymentreminderuc), nil

	case "collections_assessment":
		if r.collectionsuc == nil {
			return nil, fmt.Errorf("%s: collections use case is not configured", op)
		}

		return collectionsjob.Assess(r.logger, r.collectionsuc), nil

	case "merchant_settlement_execution":
		if r.merchantSettlement == nil || r.merchantSettlementTrace == nil {
			return nil, fmt.Errorf("%s: merchant settlement use case is not configured", op)
		}

		return merchantsettlementjob.Execution(r.logger, r.merchantSettlement, r.settlementLifecycle, r.merchantSettlementTrace), nil

	default:
		return nil, fmt.Errorf("%s: unknown task handler: %q", op, handler)
	}
}
