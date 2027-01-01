package collectionpayment

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SepRetryAdmission retains the FC collection-specific scope along with the
// shared admission evidence. Collection snapshot revision and technical
// payment attempt must both match the original command.
type SepRetryAdmission struct {
	model.SepRetryAdmission
	CollectionPaymentID     string
	SnapshotRevision        int64
	PreviousPaymentIntentID string
}

// ValidateScope rejects a receipt from another collection, revision, or
// predecessor. It does not authorize a new payment by itself.
func (a SepRetryAdmission) ValidateScope(
	collectionID string,
	revision int64,
	previousIntentID string,
	previousAttemptID string,
	mode model.SepRetryMode,
) error {
	const op = "collectionpayment.SepRetryAdmission.ValidateScope"

	if collectionID == "" || a.CollectionPaymentID != collectionID || revision < 1 ||
		a.SnapshotRevision != revision || a.PreviousPaymentIntentID != previousIntentID {
		return fmt.Errorf("%s: collection scope or previous intent differs", op)
	}

	return a.SepRetryAdmission.Validate(previousIntentID, previousAttemptID, mode)
}
