package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GuaranteeCreditAccountQueryer defines the read-only credit account view
// needed to compute how much of a business partner's organizational credit
// guarantee is committed.
type GuaranteeCreditAccountQueryer interface {
	// ListOrganizationalByBusinessPartner returns the credit accounts in the
	// given currency that draw on the business partner's guarantee: accounts of
	// credit owners with an open membership in the partner whose active credit
	// scope is organizational. Every credit kind is included. An empty result
	// is not an error.
	ListOrganizationalByBusinessPartner(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		currency model.Currency,
	) ([]model.CreditAccount, error)
}

// GuaranteeCreditAccountConnQueryer exposes guarantee credit account reads on
// a connection.
type GuaranteeCreditAccountConnQueryer interface {
	// GuaranteeCreditAccountQueryer provides shared query operations.
	GuaranteeCreditAccountQueryer
}

// GuaranteeCreditAccount reads the credit accounts backed by organizational
// credit guarantees.
type GuaranteeCreditAccount interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) GuaranteeCreditAccountConnQueryer
}
