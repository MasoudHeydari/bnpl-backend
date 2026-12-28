package merchantsettlementuc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func authoritativeRefundFingerprint(event model.AuthoritativeMerchantRefund) ([]byte, error) {
	const op = "merchantsettlementuc.authoritativeRefundFingerprint"
	event.EventID, event.CorrelationID = "", ""
	event.CreatedAt, event.NextAttemptAt, event.AppliedAt = time.Time{}, time.Time{}, nil
	event.Fingerprint = nil
	data, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("%s: encode refund identity: %w", op, err)
	}

	digest := sha256.Sum256(data)
	return digest[:], nil
}

func (uc *UseCase) applyRefundEvent(ctx context.Context, job model.AuthoritativeMerchantRefund) error {
	const op = "merchantsettlementuc.UseCase.applyRefundEvent"
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, job.ContractID)
			if err != nil {
				return fmt.Errorf("%s: lock contract before refund: %w", op, err)
			}

			queueQ := uc.adjustment.Tx(tx)
			current, err := queueQ.LockRefund(ctx, job.EventID)
			if err != nil {
				return fmt.Errorf("%s: lock refund event: %w", op, err)
			}

			if current.AppliedAt != nil {
				return nil
			}

			_, err = uc.adjustForRefundTx(ctx, tx, contract, refundRevision{
				ContractID: current.ContractID, RemainingGross: current.RemainingGrossAmountMinor,
				Key: current.RefundID, Reason: current.ReasonCode, AuthorityFingerprint: current.Fingerprint,
			})
			if err != nil {
				return err
			}

			now := uc.clock.Now().UTC()
			return queueQ.MarkRefund(ctx, repo.MarkMerchantRefund{EventID: current.EventID, NextAttemptAt: now, AppliedAt: &now})
		})
	})
}
