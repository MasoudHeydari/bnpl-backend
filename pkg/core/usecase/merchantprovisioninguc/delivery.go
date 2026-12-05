package merchantprovisioninguc

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// TODO(MERCHANT_SUSPENSION_REPORTING): Report BNPL-owned account suspension/reactivation
// through ordered durable participation progress; local origination guards remain mandatory.

// DeliverDue claims one pending report per iteration. Leases recover work after
// a process crash; a generation check prevents an expired worker overwriting a
// later delivery. Remote retries always use the original immutable report.
func (uc *UseCase) DeliverDue(ctx context.Context) error {
	const op = "merchantprovisioninguc.DeliverDue"

	for range 32 {
		if err := ctx.Err(); err != nil {
			return err
		}

		var p model.MerchantParticipation
		now := uc.clock.Now()
		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				participationQ := uc.participation.Tx(tx)
				var err error
				p, err = participationQ.ClaimDue(ctx, now, now.Add(time.Minute))
				return err
			})
		})
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return uc.observeBlockedStall(ctx, op)
		}

		if err != nil {
			return fmt.Errorf("%s: claim progress: %w", op, err)
		}

		progress := merchant.Progress{
			RequestID:           p.RequestID,
			EventID:             p.EventID,
			OwnerVersion:        p.OwnerVersion,
			DeclarationRevision: p.DeclarationRevision,
			Status:              p.ProgressStatus,
			Issues:              p.Issues,
		}
		if p.ProfileID != nil {
			progress.AccountReference = p.ProfileID.String()
		}

		sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		snapshot, sendErr := uc.client.ReportProgress(sendCtx, progress)
		cancel()
		now = uc.clock.Now()
		result := resolveDeliveryResult(p, progress, snapshot, sendErr, now, uc.client, ctx)

		if result.Status == "pending" && p.AttemptCount >= 12 {
			result.Status, result.Reason = "blocked", "merchant_retry_exhausted"
		}

		err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				participationQ := uc.participation.Tx(tx)
				return participationQ.Finish(ctx, result)
			})
		})
		if errors.Is(err, repo.ErrStaleProgressClaim) {
			uc.logger.With(
				"participation_request_id", p.RequestID.String(),
				"owner_version", p.OwnerVersion,
			).Info(log.Msg("merchant progress delivery lost lease to a newer claim"))
			uc.businessMetrics.MerchantProgressDeliveryCompleted(ctx, "stale_claim")
			continue
		}

		if err != nil {
			return fmt.Errorf("%s: persist delivery outcome: %w", op, err)
		}

		uc.recordDeliveryOutcome(ctx, result)

		if result.Status != "delivered" && result.Status != "superseded" {
			uc.logger.With(
				"participation_request_id", p.RequestID.String(),
				"reason", result.Reason,
			).Warn(log.Msg("merchant progress delivery requires retry or correction"))
		}
	}

	return uc.observeBlockedStall(ctx, op)
}

// RequeueBlockedDelivery returns one blocked report to pending for a controlled
// recovery attempt. Strict owner-version ordering is unchanged: a still-blocked
// predecessor continues to stall later reports until it is requeued and either
// delivered, superseded (revision zero only), or blocked again.
func (uc *UseCase) RequeueBlockedDelivery(
	ctx context.Context,
	requestID model.MerchantParticipationRequestID,
	ownerVersion int64,
) error {
	const op = "merchantprovisioninguc.RequeueBlockedDelivery"

	if requestID.IsZero() || ownerVersion <= 0 {
		return ErrInvalidReference
	}

	now := uc.clock.Now()
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			participationQ := uc.participation.Tx(tx)
			return participationQ.RequeueBlocked(
				ctx,
				requestID,
				ownerVersion,
				now,
				"operator_requeue",
			)
		})
	})
	if err != nil {
		return fmt.Errorf("%s: requeue blocked delivery: %w", op, err)
	}

	uc.logger.With(
		"participation_request_id", requestID.String(),
		"owner_version", ownerVersion,
	).Warn(log.Msg("merchant progress blocked delivery requeued for controlled recovery"))
	uc.businessMetrics.MerchantProgressDeliveryRequeued(ctx)

	return nil
}

func (uc *UseCase) observeBlockedStall(ctx context.Context, op string) error {
	var stalled int64
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		participationQ := uc.participation.Conn(conn)
		var err error
		stalled, err = participationQ.CountBlockedWithPendingSuccessors(ctx)
		return err
	})
	if err != nil {
		return fmt.Errorf("%s: observe blocked predecessors: %w", op, err)
	}

	uc.businessMetrics.MerchantProgressStalledByBlocked(ctx, int(stalled))
	if stalled > 0 {
		uc.logger.With(
			"stalled_blocked_predecessors", stalled,
		).Warn(log.Msg("merchant progress deliveries stalled by blocked predecessors"))
	}

	return nil
}

func (uc *UseCase) recordDeliveryOutcome(ctx context.Context, result repo.MerchantProgressDeliveryResult) {
	switch result.Status {
	case "delivered":
		uc.businessMetrics.MerchantProgressDeliveryCompleted(ctx, "delivered")

	case "superseded":
		uc.businessMetrics.MerchantProgressDeliveryCompleted(ctx, "superseded")

	case "pending":
		uc.businessMetrics.MerchantProgressDeliveryCompleted(ctx, "pending_retry")

	case "blocked":
		uc.businessMetrics.MerchantProgressDeliveryCompleted(ctx, "blocked")
		uc.businessMetrics.MerchantProgressBlocked(ctx, result.Reason)

	default:
		uc.businessMetrics.MerchantProgressDeliveryCompleted(ctx, "unknown")
	}
}

// resolveDeliveryResult maps Merchant RPC evidence to an explicit durable outcome.
// Delivered is set only when acceptance of this immutable report is confirmed.
func resolveDeliveryResult(
	p model.MerchantParticipation,
	progress merchant.Progress,
	snapshot merchant.Snapshot,
	sendErr error,
	now time.Time,
	client merchant.Client,
	ctx context.Context,
) repo.MerchantProgressDeliveryResult {
	result := repo.MerchantProgressDeliveryResult{
		RequestID:     p.RequestID,
		OwnerVersion:  p.OwnerVersion,
		LockVersion:   p.LockVersion,
		NextAttemptAt: now,
		Now:           now,
	}

	switch {
	case errors.Is(sendErr, merchant.ErrDeclarationRevisionConflict):
		// A later revision proves an earlier CHANGES_REQUESTED is
		// obsolete. At revision zero, completion may have preceded
		// delivery; never report that obsolete message as delivered.
		// Contract: revision mismatch must be rejected even when the remote
		// owner_version is greater than or equal to the claimed version.
		readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		ref, err := client.GetParticipation(readCtx, p.RequestID)
		if err != nil {
			cancel()
			result.Status, result.Reason = "pending", "merchant_reconciliation_unavailable"
			result.NextAttemptAt = now.Add(retryDelay(p.AttemptCount))
			return result
		}

		cancel()
		if ref.RequestID != p.RequestID ||
			ref.MerchantID != p.MerchantID ||
			ref.ApplicationID != p.ApplicationID ||
			ref.BusinessLine != "bnpl" ||
			ref.DeclarationRevision <= p.DeclarationRevision ||
			p.ProgressStatus != model.MerchantParticipationChangesRequested {
			result.Status, result.Reason = "blocked", "merchant_declaration_revision_conflict"
			return result
		}

		if ref.OwnerVersion < p.OwnerVersion &&
			p.DeclarationRevision == 0 &&
			ref.OwnerVersion == p.OwnerVersion-1 {
			result.Status, result.Reason = "superseded", "declaration_completed_before_delivery"
			return result
		}

		// Non-rev0 obsolete reports cannot be marked superseded under the
		// current schema CHECK. Preserve blocked until controlled recovery or
		// a future schema/contract decision allows conclusive supersession.
		result.Status, result.Reason = "blocked", "merchant_declaration_revision_conflict"
		return result

	case errors.Is(sendErr, merchant.ErrBlocked), errors.Is(sendErr, merchant.ErrReferenceNotFound):
		result.Status, result.Reason = "blocked", "merchant_contract_or_access_error"
		return result

	case sendErr != nil:
		result.Status, result.Reason = "pending", "merchant_temporary_failure"
		result.NextAttemptAt = now.Add(retryDelay(p.AttemptCount))
		return result

	case snapshot.RequestID != p.RequestID ||
		snapshot.BusinessLine != "bnpl" ||
		snapshot.OwnerVersion != p.OwnerVersion ||
		snapshot.DeclarationRevision != p.DeclarationRevision:
		result.Status, result.Reason = "blocked", "merchant_projection_mismatch"
		return result

	case snapshot.Status != progress.Status || snapshot.AccountReference != progress.AccountReference || !slices.Equal(snapshot.Issues, progress.Issues):
		result.Status, result.Reason = "blocked", "merchant_projection_mismatch"
		return result

	default:
		// Only an exact owner version, declaration revision and payload confirms delivery.
		// A later snapshot may be the result of an ignored stale report; it is not a receipt.
		result.Status = "delivered"
		return result
	}
}

func retryDelay(attempt int64) time.Duration {
	// Saturate before shifting to avoid overflow on long outages.
	exponent := max(int64(0), min(attempt-1, int64(8)))
	delay := time.Duration(1<<exponent) * time.Second
	return delay/2 + time.Duration(rand.Int64N(int64(delay/2)))
}
