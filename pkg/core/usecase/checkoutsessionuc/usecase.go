package checkoutsessionuc

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/canonicalizer/phonenumber"
	"github.com/parstis/bnpl-backend/pkg/core/checkouturl"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	returndestination "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/returndestination"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/secretbox"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/otp"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// decisionCreator is the slice of decisionuc.UseCase the checkout session
// depends on. It exists so evaluation can be exercised without a full decision
// use case.
type decisionCreator interface {
	AssessCheckoutCreditUse(context.Context, repo.Tx, model.CustomerProfile, model.Currency, time.Time) error
	CheckCheckoutPreviewFees(context.Context, repo.Tx, policymanagementuc.CustomerFinancingFeeQuery) error
	PreviewCheckoutFinancingPolicy(
		ctx context.Context,
		tx repo.Tx,
		input decisionuc.CheckoutFinancingPreviewInput,
	) (checkout.Policy, error)
	Create(ctx context.Context, input decisionuc.CreateInput) (decisionuc.CreateOutput, error)
	EvaluatePreparedPointCheckout(context.Context, decisionuc.PointEvaluationSources, decisionuc.PointEvaluationInput) (decisionuc.PointEvaluation, error)
	EvaluatePointCheckoutOptions(context.Context, decisionuc.PointEvaluationSources, []decisionuc.PointEvaluationInput) ([]decisionuc.PointCheckoutOptionAssessment, error)
	CreatePreparedPointCheckoutDecision(context.Context, decisionuc.PointEvaluationSources, decisionuc.PointEvaluationInput) (decisionuc.CreateOutput, error)
	RevalidateCheckoutOffer(
		ctx context.Context,
		input decisionuc.RevalidateCheckoutOfferInput,
	) (decisionuc.RevalidateCheckoutOfferOutput, error)
}

// contractCreator is the slice of contractuc.UseCase the checkout session
// depends on. It exists so Confirm can be exercised without a full contract
// use case.
type contractCreator interface {
	StartVerificationTimeoutCancellation(ctx context.Context, sessionID model.CheckoutSessionID) (bool, error)
	PrepareCheckoutContract(ctx context.Context, input contractuc.CreateContractInput) (contractuc.CreateContractOutput, error)
	SubmitPreparedCheckoutFulfillment(ctx context.Context, prepared contractuc.CreateContractOutput) (contractuc.CreateContractOutput, error)
	CheckoutSepActionBlocked(ctx context.Context, tx repo.Tx, attemptID model.PaymentAttemptID) (bool, error)
	CheckoutSepPredecessorIsSEP(ctx context.Context, contract model.Contract, attempt model.PaymentAttempt) (bool, error)
}

// UseCase orchestrates merchant checkout handoffs, customer identity
// verification, offer confirmation, cancellation, expiry, and merchant
// lifecycle events.
//
// Lifecycle events (completed / canceled / expired / unavailable) are written to
// the transactional outbox in the same transaction as the state change; see
// LifecycleOutbox for the delivery contract.
//
// TODO(checkout-session-metrics): decide whether create/start/cancel rates belong
// on BusinessMetrics; decisionuc/contractuc already take that dependency.
type UseCase struct {
	managedRuntime             *policymanagementuc.Runtime
	pool                       repo.Pool
	checkoutSession            repo.CheckoutSession
	merchantProfile            repo.MerchantProfile
	merchantOutlet             repo.MerchantOutlet
	customerProfile            repo.CustomerProfile
	creditAccount              repo.CreditAccount
	contract                   repo.Contract
	paymentAttempt             repo.PaymentAttempt
	installment                repo.Installment
	installmentCharge          repo.InstallmentCharge
	decisionRepo               repo.Decision
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation
	checkoutPolicies           *checkout.Registry
	decision                   decisionCreator
	contractUC                 contractCreator
	lifecycle                  *LifecycleOutbox
	random                     io.Reader
	customerPhoneBox           secretbox.Box
	returnURLPolicy            returndestination.Policy
	clock                      clock.Clock
	checkoutURLs               checkouturl.Builder
	ttl                        time.Duration
	expiryBatchSize            int
	otpHasher                  fingerprint.Hasher
	customerResolver           customer.Resolver
	customerSubjectResolver    customer.SubjectResolver
	// jurisdictions gates NEW checkout origination only. Idempotent replay of
	// an existing CheckoutSession must not consult this capability.
	jurisdictions      domaincapability.OriginationJurisdictions
	phoneCanonicalizer phonenumber.Canonicalizer
	otp                otpService
	otpTemplateID      string

	// reference admits Partner new-checkout origination via GetOutlet
	// (new_checkout_allowed). Idempotent replays never call it.
	reference            extmerchant.ReferenceClient
	versions             repo.MerchantReferenceVersions
	paymentLinkAdmission *merchantadmission.PaymentLinkGuard

	confirmationSagaRepo       repo.Saga
	confirmationSagaExecutor   saga.Executor
	confirmationSagaDefinition *ConfirmationSagaDefinition
	idGenerator                identifier.Generator

	// purchaseGate re-checks the credit scope gate when a customer is bound
	// (credit kind preview) and again at Confirm, so a membership suspension
	// that lands mid-flow blocks the purchase.
	purchaseGate purchasegate.Decider
	observer     Observer
}

// New constructs a checkout session use case.
//
// checkoutURLs builds hosted checkout page URLs from a startup-validated public
// origin. ttl bounds how long a newly created open session stays usable.
// expiryBatchSize bounds how many open sessions one expiry sweep processes.
// merchantCheckoutEventsDestination is the outbox destination (topic) of
// merchant-facing lifecycle events. customerPhoneBox envelope-encrypts
// external customer phones at rest. Public checkout tokens are drawn from
// crypto/rand.
//
// Partner checkout: customerResolver maps the Merchant-asserted phone to a
// Customer Reference Service customer_id during offer preparation (Create when
// mode is on_create, or Start when mode is on_start); otpHasher fingerprints
// phone rate-limit keys for the hosted-checkout OTP authorizer; otp issues and
// verifies SMS challenges. otpTemplateID selects the Notification template for
// hosted checkout OTP delivery.
func New(
	pool repo.Pool,
	checkoutSession repo.CheckoutSession,
	merchantProfile repo.MerchantProfile,
	merchantOutlet repo.MerchantOutlet,
	customerProfile repo.CustomerProfile,
	creditAccount repo.CreditAccount,
	contract repo.Contract,
	paymentAttempt repo.PaymentAttempt,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	decisionRepo repo.Decision,
	checkoutDecisionAllocation repo.CheckoutDecisionAllocation,
	checkoutPolicies *checkout.Registry,
	managedRuntime *policymanagementuc.Runtime,
	decision *decisionuc.UseCase,
	contractUC *contractuc.UseCase,
	outbox repo.Outbox,
	idGenerator identifier.Generator,
	merchantCheckoutEventsDestination string,
	customerPhoneBox secretbox.Box,
	returnURLPolicy returndestination.Policy,
	clk clock.Clock,
	checkoutURLs checkouturl.Builder,
	ttl time.Duration,
	expiryBatchSize int,
	otpHasher fingerprint.Hasher,
	customerResolver customer.Resolver,
	customerSubjectResolver customer.SubjectResolver,
	jurisdictions domaincapability.OriginationJurisdictions,
	phoneCanonicalizer phonenumber.Canonicalizer,
	otpUC *otp.UseCase,
	otpTemplateID string,
	reference extmerchant.ReferenceClient,
	versions repo.MerchantReferenceVersions,
	paymentLinkAdmission *merchantadmission.PaymentLinkGuard,
	confirmationSagaRepo repo.Saga,
	confirmationSagaExecutor saga.Executor,
	confirmationSagaDefinition *ConfirmationSagaDefinition,
	purchaseGate purchasegate.Decider,
	observer Observer,
) (*UseCase, error) {
	const op = "checkoutsessionuc.New"

	if err := paymentLinkAdmission.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if checkoutSession == nil {
		return nil, fmt.Errorf("%s: checkout session repository is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if merchantOutlet == nil {
		return nil, fmt.Errorf("%s: merchant branch profile repository is required", op)
	}

	if customerProfile == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if creditAccount == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if contract == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if paymentAttempt == nil {
		return nil, fmt.Errorf("%s: payment attempt repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if installmentCharge == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if decisionRepo == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if checkoutDecisionAllocation == nil {
		return nil, fmt.Errorf("%s: checkout decision allocation repository is required", op)
	}

	if checkoutPolicies == nil {
		return nil, fmt.Errorf("%s: checkout policy registry is required", op)
	}

	runtimeErr := managedRuntime.Validate()
	if runtimeErr != nil {
		return nil, fmt.Errorf("%s: validate managed policy runtime: %w", op, runtimeErr)
	}

	if decision == nil {
		return nil, fmt.Errorf("%s: decision use case is required", op)
	}

	if contractUC == nil {
		return nil, fmt.Errorf("%s: contract use case is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: identifier generator is required", op)
	}

	if customerPhoneBox == nil {
		return nil, fmt.Errorf("%s: customer phone box is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if checkoutURLs.IsZero() {
		return nil, fmt.Errorf("%s: checkout url builder is required", op)
	}

	lifecycle, err := NewLifecycleOutbox(
		merchantProfile,
		outbox,
		idGenerator,
		merchantCheckoutEventsDestination,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: create lifecycle outbox: %w", op, err)
	}

	if ttl <= 0 {
		return nil, fmt.Errorf("%s: positive checkout session ttl is required", op)
	}

	if expiryBatchSize <= 0 {
		return nil, fmt.Errorf("%s: positive checkout session expiry batch size is required", op)
	}

	if otpHasher == nil {
		return nil, fmt.Errorf("%s: otp hasher is required", op)
	}

	if customerResolver == nil {
		return nil, fmt.Errorf("%s: customer resolver is required", op)
	}

	if customerSubjectResolver == nil {
		return nil, fmt.Errorf("%s: customer subject resolver is required", op)
	}

	if jurisdictions == nil {
		return nil, fmt.Errorf("%s: jurisdiction capability is required", op)
	}

	if phoneCanonicalizer == nil {
		return nil, fmt.Errorf("%s: phone canonicalizer is required", op)
	}

	if otpUC == nil {
		return nil, fmt.Errorf("%s: otp use case is required", op)
	}

	if otpTemplateID == "" {
		return nil, fmt.Errorf("%s: otp template id is required", op)
	}

	if confirmationSagaRepo == nil {
		return nil, fmt.Errorf("%s: confirmation saga repository is required", op)
	}

	if confirmationSagaExecutor == nil {
		return nil, fmt.Errorf("%s: confirmation saga executor is required", op)
	}

	if confirmationSagaDefinition == nil {
		return nil, fmt.Errorf("%s: confirmation saga definition is required", op)
	}

	if versions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	if reference == nil {
		return nil, fmt.Errorf("%s: merchant reference client is required", op)
	}

	if purchaseGate == nil {
		return nil, fmt.Errorf("%s: purchase gate is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	return &UseCase{
		managedRuntime:             managedRuntime,
		pool:                       pool,
		checkoutSession:            checkoutSession,
		merchantProfile:            merchantProfile,
		merchantOutlet:             merchantOutlet,
		customerProfile:            customerProfile,
		creditAccount:              creditAccount,
		contract:                   contract,
		paymentAttempt:             paymentAttempt,
		installment:                installment,
		installmentCharge:          installmentCharge,
		decisionRepo:               decisionRepo,
		checkoutDecisionAllocation: checkoutDecisionAllocation,
		checkoutPolicies:           checkoutPolicies,
		decision:                   decision,
		contractUC:                 contractUC,
		lifecycle:                  lifecycle,
		random:                     rand.Reader,
		customerPhoneBox:           customerPhoneBox,
		returnURLPolicy:            returnURLPolicy,
		clock:                      clk,
		checkoutURLs:               checkoutURLs,
		ttl:                        ttl,
		expiryBatchSize:            expiryBatchSize,
		otpHasher:                  otpHasher,
		customerResolver:           customerResolver,
		customerSubjectResolver:    customerSubjectResolver,
		jurisdictions:              jurisdictions,
		phoneCanonicalizer:         phoneCanonicalizer,
		otp:                        otpUC,
		otpTemplateID:              otpTemplateID,
		reference:                  reference,
		versions:                   versions,
		paymentLinkAdmission:       paymentLinkAdmission,
		confirmationSagaRepo:       confirmationSagaRepo,
		confirmationSagaExecutor:   confirmationSagaExecutor,
		confirmationSagaDefinition: confirmationSagaDefinition,
		idGenerator:                idGenerator,
		purchaseGate:               purchaseGate,
		observer:                   observer,
	}, nil
}
