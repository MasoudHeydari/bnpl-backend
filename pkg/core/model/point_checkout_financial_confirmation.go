package model

import (
	"time"

	"github.com/google/uuid"
)

// PointCheckoutFinancialConfirmation is the durable claim to begin work for
// one published checkout. It is not a payment, provider acknowledgement, or
// evidence that funds moved. An existing claim may be read for reconciliation
// after the Point or link stops accepting new purchases.
type PointCheckoutFinancialConfirmation struct {
	Source             PointCheckoutSource
	BuyerSubjectID     ExternalSubjectID
	ActivationRevision int64
	DecisionID         DecisionID
	ContractID         ContractID
	Destination        SettlementDestinationReference
	CommandID          uuid.UUID
	ClaimedAt          time.Time
}
