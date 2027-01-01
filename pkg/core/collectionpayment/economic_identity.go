package collectionpayment

import (
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ItemIDForInstallment identifies the economic item, not a collection attempt.
// The installment UUID is immutable and independent of batch composition.
func ItemIDForInstallment(installmentID model.InstallmentID) uuid.UUID {
	return uuid.NewSHA1(installmentID.UUID(), []byte("bnpl.collection.item.v1"))
}

// PrincipalComponentID identifies the recognized principal component of an
// installment. A change to its economics requires authoritative evidence,
// never a new identifier derived from a different request or amount.
func PrincipalComponentID(installmentID model.InstallmentID) uuid.UUID {
	return uuid.NewSHA1(ItemIDForInstallment(installmentID), []byte("bnpl.collection.principal.v1"))
}

// PrincipalAllocationID identifies the single principal recovery allocation.
// Other authorized components and distributions need distinct domain identities.
func PrincipalAllocationID(installmentID model.InstallmentID) uuid.UUID {
	return uuid.NewSHA1(PrincipalComponentID(installmentID), []byte("bnpl.collection.receivable-recovery.v1"))
}
