package agreementuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/pdf"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase manages agreement templates, agreements, and signer acceptances.
type UseCase struct {
	environment        model.RuntimeEnvironment
	generationSource   GenerationSource
	merchantReference  merchant.ReferenceClient
	merchantVersions   repo.MerchantReferenceVersions
	pool               repo.Pool
	agreements         repo.Agreement
	guaranteeAccounts  repo.GuaranteeCreditAccount
	commandReceipts    repo.CommandReceipts
	merchantProfiles   repo.MerchantProfile
	signingAuthorities repo.SigningAuthority
	decisions          repo.Decision
	store              objectstorage.Store
	renderer           pdf.Renderer
	idGenerator        identifier.Generator
	fingerprintHasher  fingerprint.Hasher
	clock              clock.Clock
}

// New constructs the agreement use case.
//
// Agreement documents are legal evidence, so a disabled (noop) object store is
// rejected in production. In other environments a disabled store is accepted
// at construction but every document write still fails closed.
func New(
	pool repo.Pool,
	agreements repo.Agreement,
	guaranteeAccounts repo.GuaranteeCreditAccount,
	signingAuthorities repo.SigningAuthority,
	decisions repo.Decision,
	store objectstorage.Store,
	renderer pdf.Renderer,
	idGenerator identifier.Generator,
	fingerprintHasher fingerprint.Hasher,
	clk clock.Clock,
	env model.RuntimeEnvironment,
	merchantProfiles repo.MerchantProfile,
	commandReceipts repo.CommandReceipts,
	generationSource GenerationSource,
	merchantReference merchant.ReferenceClient,
	merchantVersions repo.MerchantReferenceVersions,
) (*UseCase, error) {
	const op = "agreementuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if agreements == nil {
		return nil, fmt.Errorf("%s: agreement repository is required", op)
	}

	if guaranteeAccounts == nil {
		return nil, fmt.Errorf("%s: guarantee accounts are required", op)
	}

	if signingAuthorities == nil {
		return nil, fmt.Errorf("%s: signing authority repository is required", op)
	}

	if decisions == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if store == nil {
		return nil, fmt.Errorf("%s: object store is required", op)
	}

	if renderer == nil {
		return nil, fmt.Errorf("%s: pdf renderer is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint hasher is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if merchantProfiles == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if commandReceipts == nil {
		return nil, fmt.Errorf("%s: command receipts repository is required", op)
	}

	if generationSource == nil {
		return nil, fmt.Errorf("%s: agreement generation source is required", op)
	}

	if merchantReference == nil {
		return nil, fmt.Errorf("%s: merchant reference client is required", op)
	}

	if merchantVersions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	if env == model.ProductionRuntimeEnvironment && objectstorage.IsDisabled(store) {
		return nil, fmt.Errorf("%s: a disabled object store is not allowed in production", op)
	}

	return &UseCase{
		environment:        env,
		merchantProfiles:   merchantProfiles,
		commandReceipts:    commandReceipts,
		generationSource:   generationSource,
		merchantReference:  merchantReference,
		merchantVersions:   merchantVersions,
		pool:               pool,
		agreements:         agreements,
		guaranteeAccounts:  guaranteeAccounts,
		signingAuthorities: signingAuthorities,
		decisions:          decisions,
		store:              store,
		renderer:           renderer,
		idGenerator:        idGenerator,
		fingerprintHasher:  fingerprintHasher,
		clock:              clk,
	}, nil
}
