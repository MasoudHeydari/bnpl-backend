package customercredituc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extcreditassessment "github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// InitialCreditSource selects the initial-credit terms for fresh origination.
// Production wiring uses the managed policymanagementuc.Runtime; any other
// implementation is an explicit, test-only dependency installed with
// WithInitialCreditSource.
type InitialCreditSource interface {
	CurrentInitialCredit(
		ctx context.Context,
		tx repo.Tx,
		kind model.CreditKind,
		currency model.Currency,
		scope model.CreditAllocationScope,
		owner model.CreditOwnerID,
	) (initialcreditlimit.Policy, error)
}

// UseCase orchestrates customer credit summary reads and governed limit assignments.
type UseCase struct {
	collectionsPolicy      collections.Policy
	managedRuntime         *policymanagementuc.Runtime
	initialCredit          InitialCreditSource
	pool                   repo.Pool
	customerProfile        repo.CustomerProfile
	creditAccount          repo.CreditAccount
	decision               repo.Decision
	customerRestriction    repo.CustomerRestriction
	installment            repo.Installment
	defaultEpisode         repo.DefaultEpisode
	outbox                 repo.Outbox
	clock                  clock.Clock
	fingerprintHasher      fingerprint.Hasher
	creditAssessmentClient extcreditassessment.Client
	customerResolver       extcustomer.Resolver
	policyAssignment       repo.PolicyAssignment
	sharedCredit           repo.SharedCredit
	creditAllocation       repo.CreditAllocation
	creditOwners           repo.CreditOwner
	initialLimitPolicies   *initialcreditlimit.Registry
	defaultInitialLimitRef policy.Ref
	monthlyLimitRef        policy.Ref
	auditDestination       string
	idGenerator            identifier.Generator
	observer               Observer
	logger                 log.Logger
	purchaseGate           purchasegate.Decider
	orgGuarantee           purchasegate.OrganizationalGuarantee
}

// New constructs a customer credit use case.
func New(
	pool repo.Pool,
	customerProfile repo.CustomerProfile,
	creditAccount repo.CreditAccount,
	decision repo.Decision,
	customerRestriction repo.CustomerRestriction,
	installment repo.Installment,
	defaultEpisode repo.DefaultEpisode,
	outbox repo.Outbox,
	clk clock.Clock,
	fingerprintHasher fingerprint.Hasher,
	creditAssessmentClient extcreditassessment.Client,
	customerResolver extcustomer.Resolver,
	policyAssignment repo.PolicyAssignment,
	initialLimitPolicies *initialcreditlimit.Registry,
	defaultInitialLimitRef policy.Ref,
	auditDestination string,
	idGenerator identifier.Generator,
	collectionsPolicy collections.Policy,
	observer Observer,
	sharedCredit repo.SharedCredit,
	creditAllocation repo.CreditAllocation,
	monthlyLimitRef policy.Ref,
	logger log.Logger,
	purchaseGate purchasegate.Decider,
	orgGuarantee purchasegate.OrganizationalGuarantee,
) (*UseCase, error) {
	const op = "customercredituc.New"

	if collectionsPolicy == nil {
		return nil, fmt.Errorf("%s: collections policy is required", op)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if customerProfile == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if creditAccount == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if decision == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if customerRestriction == nil {
		return nil, fmt.Errorf("%s: customer restriction repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if defaultEpisode == nil {
		return nil, fmt.Errorf("%s: default episode repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint generator is required", op)
	}

	if creditAssessmentClient == nil {
		return nil, fmt.Errorf("%s: credit assessment client is required", op)
	}

	if customerResolver == nil {
		return nil, fmt.Errorf("%s: customer resolver is required", op)
	}

	if policyAssignment == nil {
		return nil, fmt.Errorf("%s: policy assignment repository is required", op)
	}

	if initialLimitPolicies == nil {
		return nil, fmt.Errorf("%s: initial limit policy registry is required", op)
	}

	if defaultInitialLimitRef.ID == "" || defaultInitialLimitRef.Version == "" {
		return nil, fmt.Errorf("%s: default initial limit policy ref is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: identifier generator is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	if sharedCredit == nil {
		return nil, fmt.Errorf("%s: shared credit repository is required", op)
	}

	if creditAllocation == nil {
		return nil, fmt.Errorf("%s: credit allocation repository is required", op)
	}

	if monthlyLimitRef.ID == "" || monthlyLimitRef.Version == "" {
		return nil, fmt.Errorf("%s: monthly limit policy ref is required", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	if purchaseGate == nil {
		return nil, fmt.Errorf("%s: purchase gate is required", op)
	}

	if orgGuarantee == nil {
		return nil, fmt.Errorf("%s: organizational guarantee is required", op)
	}

	return &UseCase{
		pool:                   pool,
		collectionsPolicy:      collectionsPolicy,
		customerProfile:        customerProfile,
		creditAccount:          creditAccount,
		decision:               decision,
		customerRestriction:    customerRestriction,
		installment:            installment,
		defaultEpisode:         defaultEpisode,
		outbox:                 outbox,
		clock:                  clk,
		fingerprintHasher:      fingerprintHasher,
		creditAssessmentClient: creditAssessmentClient,
		customerResolver:       customerResolver,
		policyAssignment:       policyAssignment,
		sharedCredit:           sharedCredit,
		creditAllocation:       creditAllocation,
		logger:                 logger,
		purchaseGate:           purchaseGate,
		orgGuarantee:           orgGuarantee,
		initialLimitPolicies:   initialLimitPolicies,
		defaultInitialLimitRef: defaultInitialLimitRef,
		monthlyLimitRef:        monthlyLimitRef,
		auditDestination:       auditDestination,
		idGenerator:            idGenerator,
		observer:               observer,
	}, nil
}

// WithManagedPolicies wires business-owned terms for new credit allocations.
// The runtime is mandatory for production origination and must be installed
// during bootstrap before the use case serves requests. Existing account and
// Decision snapshots are unaffected.
func (uc *UseCase) WithManagedPolicies(runtime *policymanagementuc.Runtime) error {
	const op = "customercredituc.UseCase.WithManagedPolicies"

	if runtime == nil {
		return fmt.Errorf("%s: managed policy runtime is required", op)
	}

	uc.managedRuntime = runtime
	uc.initialCredit = runtime

	return nil
}

// WithInitialCreditSource replaces only the current-origination term source.
// It exists so tests can supply deterministic terms without a database-backed
// managed runtime; production wiring must use WithManagedPolicies.
func (uc *UseCase) WithInitialCreditSource(source InitialCreditSource) {
	uc.initialCredit = source
}

// WithCreditOwners installs the scope-generation fence before requests can be
// submitted or processed. Allocation never infers it from a lease or profile.
func (uc *UseCase) WithCreditOwners(owners repo.CreditOwner) error {
	if owners == nil {
		return fmt.Errorf("customer credit requires the credit owner scope repository")
	}

	uc.creditOwners = owners
	return nil
}
