// Package repaymentbatchuc orchestrates FC CollectionPayment v1 (target draft) collections over immutable,
// locally reserved installments. It never decides monetary truth and never
// makes a network call inside a PostgreSQL transaction.
package repaymentbatchuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const defaultReconciliationInterval = 30 * time.Second

// PostedApplier performs the entire local settlement in one caller-owned TX:
// installment marks, charge marks, contract principal, credit exposure and
// immutable credit journal entries. It must be idempotent per FC allocation ID.
type PostedApplier interface {
	ApplyPosted(ctx context.Context, tx repo.Tx, plan collectionpayment.Plan, result extcollection.Result) error
}

// UseCase owns only a batch's local lifecycle; FC owns provider and ledger.
type UseCase struct {
	pool         repo.Pool
	batches      repo.RepaymentBatch
	financial    extcollection.Client
	executions   repo.FinancialCommandExecutions
	customer     repo.CustomerProfile
	installments repo.Installment
	contracts    repo.Contract
	accounts     repo.CreditAccount
	merchants    repo.MerchantProfile
	charges      repo.InstallmentCharge
	idGenerator  identifier.Generator
	instructions FinancialInstructionsResolver
	applier      PostedApplier
	clock        clock.Clock
	// reassessCustomer runs after an authoritative posted settlement commits.
	// Wired from bootstrap to collectionsuc.AssessCustomer; errors are returned
	// for durable retry without undoing an authoritative posting.
	reassessCustomer func(context.Context, model.CustomerID) error
}

// New requires all local lifecycle, ownership and plan creation dependencies.
// Resolution of authoritative financial instructions remains a separate,
// optional capability until the external provisioning contract is available.
func New(
	pool repo.Pool,
	batches repo.RepaymentBatch,
	financial extcollection.Client,
	executions repo.FinancialCommandExecutions,
	customer repo.CustomerProfile,
	installments repo.Installment,
	contracts repo.Contract,
	accounts repo.CreditAccount,
	merchants repo.MerchantProfile,
	charges repo.InstallmentCharge,
	idGenerator identifier.Generator,
	applier PostedApplier,
	clk clock.Clock,
	reassessCustomer func(context.Context, model.CustomerID) error,
) (*UseCase, error) {
	const op = "repaymentbatchuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if batches == nil {
		return nil, fmt.Errorf("%s: repayment batch repository is required", op)
	}

	if financial == nil {
		return nil, fmt.Errorf("%s: financial collection payment client is required", op)
	}

	if executions == nil {
		return nil, fmt.Errorf("%s: financial command executions are required", op)
	}

	if customer == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if installments == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if contracts == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if accounts == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if merchants == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if charges == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if applier == nil {
		return nil, fmt.Errorf("%s: posted applier is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if reassessCustomer == nil {
		return nil, fmt.Errorf("%s: collections reassessment is required", op)
	}

	return &UseCase{
		pool:             pool,
		batches:          batches,
		financial:        financial,
		executions:       executions,
		customer:         customer,
		installments:     installments,
		contracts:        contracts,
		accounts:         accounts,
		merchants:        merchants,
		charges:          charges,
		idGenerator:      idGenerator,
		applier:          applier,
		clock:            clk,
		reassessCustomer: reassessCustomer,
	}, nil
}

func (uc *UseCase) now() time.Time { return uc.clock.Now().UTC() }

// WithFinancialInstructionsResolver must be called only with a trusted adapter
// whose data originates from authorized Financial provisioning. A missing
// resolver always fails closed and does not reserve customer installments.
func (uc *UseCase) WithFinancialInstructionsResolver(resolver FinancialInstructionsResolver) *UseCase {
	uc.instructions = resolver
	return uc
}
