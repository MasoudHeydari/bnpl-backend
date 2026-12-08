package merchantparticipationuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase manages merchant participation requests.
type UseCase struct {
	agreements              repo.Agreement
	statusWriter            repo.MerchantParticipationStatusWriter
	pool                    repo.Pool
	requests                repo.MerchantParticipationRequest
	merchantProfile         repo.MerchantProfile
	decisions               repo.Decision
	outbox                  repo.Outbox
	reference               merchant.ReferenceClient
	fingerprintHasher       fingerprint.Hasher
	ids                     identifier.Generator
	clock                   clock.Clock
	commandReceipts         repo.CommandReceipts
	versions                repo.MerchantReferenceVersions
	evidence                repo.ManagedPolicy
	notificationDestination string
}

// New constructs the participation use case.
//
// notificationDestination is the outbox destination of the optional
// participation notification event. An empty destination disables the
// notification: no outbox message is written. Merchant acknowledgement of the
// event is never required.
func New(
	pool repo.Pool,
	requests repo.MerchantParticipationRequest,
	merchantProfile repo.MerchantProfile,
	decisions repo.Decision,
	outbox repo.Outbox,
	reference merchant.ReferenceClient,
	fingerprintHasher fingerprint.Hasher,
	ids identifier.Generator,
	clk clock.Clock,
	notificationDestination string,
	commandReceipts repo.CommandReceipts,
	versions repo.MerchantReferenceVersions,
	evidence repo.ManagedPolicy,
) (*UseCase, error) {
	const op = "merchantparticipationuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if requests == nil {
		return nil, fmt.Errorf("%s: participation request repository is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if decisions == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox is required", op)
	}

	if reference == nil {
		return nil, fmt.Errorf("%s: merchant reference client is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint hasher is required", op)
	}

	if ids == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if commandReceipts == nil || versions == nil || evidence == nil {
		return nil, fmt.Errorf("%s: command receipts, commercial versions, and Decision evidence are required", op)
	}

	return &UseCase{
		commandReceipts:         commandReceipts,
		versions:                versions,
		evidence:                evidence,
		pool:                    pool,
		requests:                requests,
		merchantProfile:         merchantProfile,
		decisions:               decisions,
		outbox:                  outbox,
		reference:               reference,
		fingerprintHasher:       fingerprintHasher,
		ids:                     ids,
		clock:                   clk,
		notificationDestination: notificationDestination,
	}, nil
}
