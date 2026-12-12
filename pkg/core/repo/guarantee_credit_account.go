package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GuaranteeCreditAccountQueryer reads the immutable account attribution and
// pending exposure in one statement, independent of current enrollment.
type GuaranteeCreditAccountQueryer interface {
	ListOrganizationalByBusinessPartner(
		context.Context,
		model.BusinessPartnerID,
		model.Currency,
	) ([]model.GuaranteeAccountCommitment, error)
}

// GuaranteeCreditAccountConnQueryer reads commitments without acquiring an enrollment fence.
type GuaranteeCreditAccountConnQueryer interface {
	GuaranteeCreditAccountQueryer
}

// GuaranteeCreditAccountTxQueryer reads sponsored commitments in the caller transaction.
type GuaranteeCreditAccountTxQueryer interface {
	GuaranteeCreditAccountQueryer
	// LockBusinessPartner is the same row fence used by membership lifecycle
	// writers. It must precede Agreement, Policy Family and CreditAccount locks.
	LockBusinessPartner(context.Context, model.BusinessPartnerID) (model.BusinessPartner, error)
	GetBusinessPartner(context.Context, model.BusinessPartnerID) (model.BusinessPartner, error)
}

// GuaranteeCreditAccount binds sponsor commitment reads to the caller’s connection or transaction.
type GuaranteeCreditAccount interface {
	Conn(Conn) GuaranteeCreditAccountConnQueryer
	Tx(Tx) GuaranteeCreditAccountTxQueryer
}
