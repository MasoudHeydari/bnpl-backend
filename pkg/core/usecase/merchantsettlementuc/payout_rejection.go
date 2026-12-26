package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const payoutRejectionOperation = "merchant_settlement.request_requires_review"

type payoutRejection struct {
	Reason extcheckoutpayment.FailureClass
}

func payoutRejectionID(commandID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.request-rejection.v1:"+commandID.String()))
}

// A permanent rejection is evidence for manual reconciliation, not proof
// that the allocation was absent. Preserve the exact request and never
// replace the destination, position or request identity on this outcome.
func (w *SettlementLifecycle) persistPayoutRejection(ctx context.Context, tx repo.Tx, id uuid.UUID, evidence settlementPayoutCommandEvidence, cause error) error {
	var classified *extcheckoutpayment.ClassifiedFailure
	if !errors.As(cause, &classified) || !classified.Class.RequiresOperationalIntervention() {
		return nil
	}

	_, err := commandreceipt.Run(ctx, w.receipts, tx, id, payoutRejectionOperation, evidence, func() (payoutRejection, error) {
		return payoutRejection{Reason: classified.Class}, nil
	})
	return err
}

func (w *SettlementLifecycle) requirePayoutNotRejected(ctx context.Context, tx repo.Tx, id uuid.UUID, evidence settlementPayoutCommandEvidence) error {
	if err := w.receipts.Lock(ctx, tx, id); err != nil {
		return err
	}

	row, err := w.receipts.Get(ctx, tx, id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	fingerprint, err := commandreceipt.Fingerprint(evidence)
	if err != nil {
		return err
	}

	rejection, err := commandreceipt.Decode[payoutRejection](row, payoutRejectionOperation, fingerprint)
	if err != nil {
		return err
	}
	if !rejection.Reason.RequiresOperationalIntervention() {
		return cerr.Conflict(fmt.Errorf("invalid persisted payout rejection"))
	}

	return cerr.Conflict(extcheckoutpayment.NewFailure(rejection.Reason, fmt.Errorf("previous payout request requires financial review")))
}
