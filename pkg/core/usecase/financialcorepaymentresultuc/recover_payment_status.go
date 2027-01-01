package financialcorepaymentresultuc

import (
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	// PaymentStatusRecoveryEventType identifies a BNPL-initiated GetPaymentStatus
	// recovery wake-up. It is not a Financial Core Kafka contract.
	PaymentStatusRecoveryEventType = "bnpl.payment_status_recovery.v1"

	// PaymentStatusRecoverySourceService identifies BNPL as the recovery actor.
	PaymentStatusRecoverySourceService = financialCoreBNPLSourceService

	paymentStatusRecoveryEventVersion = "1"
)

// ErrPaymentStillInFlight means Financial Core reported REQUIRES_ACTION or
// PROCESSING. That is not a payment failure; callers must retry later.
var ErrPaymentStillInFlight = errors.New("financial core payment is still in flight")

func paymentStatusRecoveryEventID(attemptID model.PaymentAttemptID, generation int) string {
	return fmt.Sprintf("bnpl.payment_status_recovery:%s:%d", attemptID, generation)
}
