package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// BusinessPartnerObligationQueryer defines read-only operations over the
// historical Contract ↔ BusinessPartner ↔ Guarantee relationship.
type BusinessPartnerObligationQueryer interface {
	// GetContractLink returns the link between the partner and the contract.
	// It reports resource-not-found when the contract is not tied to the
	// partner, so callers cannot tell a foreign contract from a missing one.
	//
	// Membership termination and guarantee expiry never remove a link.
	GetContractLink(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		contractID model.ContractID,
	) (model.BusinessPartnerContractLink, error)

	// ListContractLinks returns the contracts tied to the partner that carry
	// obligations (active, canceling, defaulted, completed) ordered by
	// created_at DESC, id DESC using keyset pagination.
	//
	// An empty result is not an error.
	ListContractLinks(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		page pagination.KeysetRequest,
	) ([]model.BusinessPartnerContractLink, error)
}

// BusinessPartnerObligationConnQueryer exposes obligation reads on a connection.
type BusinessPartnerObligationConnQueryer interface {
	// BusinessPartnerObligationQueryer provides shared query operations.
	BusinessPartnerObligationQueryer
}

// BusinessPartnerObligationTxQueryer exposes obligation reads inside a transaction.
type BusinessPartnerObligationTxQueryer interface {
	// BusinessPartnerObligationQueryer provides shared query operations.
	BusinessPartnerObligationQueryer
}

// BusinessPartnerObligation reads the contracts a business partner stands
// behind. It is derived from immutable membership history and writes nothing.
type BusinessPartnerObligation interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) BusinessPartnerObligationConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) BusinessPartnerObligationTxQueryer
}
