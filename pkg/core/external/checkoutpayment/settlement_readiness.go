package checkoutpayment

import "errors"

// ErrSettlementDestinationNotReady identifies an authoritative negative result
// from the read-only settlement destination readiness contract. A transport
// failure, even a conflict, does not establish this business outcome.
var ErrSettlementDestinationNotReady = errors.New("merchant settlement destination not ready")
