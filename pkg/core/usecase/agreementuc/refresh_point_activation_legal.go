package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// RefreshPointActivationLegal reloads exact issued documents in one read-only
// snapshot, releases the database connection, then uses the existing legal
// provider to verify their common frozen party. It does not expose personal
// data, persist a consent, or replace a missing legal reference.
func (uc *UseCase) RefreshPointActivationLegal(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointActivationEvidence,
) (PointActivationLegalObservation, error) {
	return uc.refreshPointLegal(ctx, scope, evidence, model.PendingReadinessAcceptancePointStatus)
}
