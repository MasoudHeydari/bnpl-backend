package repaymentreminderuc

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	notificationv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/defaultnotification/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/shortlinkuc"
)

// DefaultNoticeEvaluator provides collections-episode notice eligibility.
type DefaultNoticeEvaluator interface {
	DefaultNoticeOnTx(context.Context, repo.Tx, model.CustomerID, time.Time) (notificationv1.Eligibility, error)
}

// UseCase evaluates installment due schedules and persists independently
// eligible reminder SMS requests via the transactional outbox.
type UseCase struct {
	defaultNotice        DefaultNoticeEvaluator
	pool                 repo.Pool
	installment          repo.Installment
	contract             repo.Contract
	repaymentReminder    repo.RepaymentReminder
	paymentAttempt       repo.PaymentAttempt
	decision             repo.Decision
	checkoutPolicies     *checkout.Registry
	outbox               repo.Outbox
	shortLink            *shortlinkuc.UseCase
	clock                clock.Clock
	idGenerator          identifier.Generator
	businessMetrics      metrics.BusinessMetrics
	managedRuntime       *policymanagementuc.Runtime
	notificationTopic    string
	publicHost           string
	repaymentDestination string
	batchSize            int
	maxReminderLeadDays  uint
}

// New constructs a repayment reminder use case.
func New(
	pool repo.Pool,
	installment repo.Installment,
	contract repo.Contract,
	repaymentReminder repo.RepaymentReminder,
	paymentAttempt repo.PaymentAttempt,
	decision repo.Decision,
	checkoutPolicies *checkout.Registry,
	outbox repo.Outbox,
	shortLink *shortlinkuc.UseCase,
	clk clock.Clock,
	idGenerator identifier.Generator,
	businessMetrics metrics.BusinessMetrics,
	notificationTopic string,
	publicHost string,
	repaymentDestination string,
	batchSize int,
	managedRuntime *policymanagementuc.Runtime,
	defaultNotice DefaultNoticeEvaluator,
) (*UseCase, error) {
	const op = "repaymentreminderuc.New"

	if err := managedRuntime.Validate(); err != nil {
		return nil, fmt.Errorf("%s: managed policy runtime is required: %w", op, err)
	}

	if missingDefaultNoticeEvaluator(defaultNotice) {
		return nil, fmt.Errorf("%s: default notice evaluator is required", op)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if contract == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if repaymentReminder == nil {
		return nil, fmt.Errorf("%s: repayment reminder repository is required", op)
	}

	if paymentAttempt == nil {
		return nil, fmt.Errorf("%s: payment attempt repository is required", op)
	}

	if decision == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if checkoutPolicies == nil {
		return nil, fmt.Errorf("%s: checkout policy registry is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if shortLink == nil {
		return nil, fmt.Errorf("%s: short link use case is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	if strings.TrimSpace(notificationTopic) == "" {
		return nil, fmt.Errorf("%s: notification topic is required", op)
	}

	// Public host and repayment destination may be empty when reminder dispatch
	// is disabled. DispatchBatch fail-closes if they are missing so SMS cannot
	// be sent with an unusable short link.
	if batchSize <= 0 {
		return nil, fmt.Errorf("%s: batch size must be positive", op)
	}

	if err := reminderv1.ValidateTerms(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	maxLead, err := checkoutPolicies.MaxReminderLeadDays()
	if err != nil {
		return nil, fmt.Errorf("%s: checkout reminder discovery horizon: %w", op, err)
	}

	return &UseCase{
		managedRuntime:       managedRuntime,
		defaultNotice:        defaultNotice,
		pool:                 pool,
		installment:          installment,
		contract:             contract,
		repaymentReminder:    repaymentReminder,
		paymentAttempt:       paymentAttempt,
		decision:             decision,
		checkoutPolicies:     checkoutPolicies,
		outbox:               outbox,
		shortLink:            shortLink,
		clock:                clk,
		idGenerator:          idGenerator,
		businessMetrics:      businessMetrics,
		notificationTopic:    strings.TrimSpace(notificationTopic),
		publicHost:           strings.TrimSpace(strings.TrimSuffix(publicHost, "/")),
		repaymentDestination: strings.TrimSpace(repaymentDestination),
		batchSize:            batchSize,
		maxReminderLeadDays:  max(maxLead, configuredcheckout.MaxReminderLeadDays),
	}, nil
}

func missingDefaultNoticeEvaluator(evaluator DefaultNoticeEvaluator) bool {
	value := reflect.ValueOf(evaluator)
	switch value.Kind() {
	case reflect.Invalid:
		return true

	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()

	default:
		return false
	}
}

// errConcurrentSemanticReminder forces a transaction rollback when another
// worker already persisted the same semantic notification identity, so the
// Short Link insert from the losing attempt is not committed as an orphan.
var errConcurrentSemanticReminder = errors.New("concurrent semantic reminder")
