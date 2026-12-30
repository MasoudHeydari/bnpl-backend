package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/installmentpaymentreconciliation"
	"github.com/parstis/bnpl-backend/pkg/core/event/paymentapplication"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const CollectionAccountedEventType = "financial.collection-payment.accounted.v2"

// AccountedNotificationProcessor records transport identity in the existing
// durable Inbox. Accounting remains exclusively owned by the same Collection
// reconciliation path used by polling, never by the notification itself.
type AccountedNotificationProcessor struct {
	uc     *UseCase
	inbox  repo.Inbox
	hasher fingerprint.Hasher
}

func NewAccountedNotificationProcessor(uc *UseCase, inbox repo.Inbox, hasher fingerprint.Hasher) (*AccountedNotificationProcessor, error) {
	const op = "repaymentbatchuc.NewAccountedNotificationProcessor"
	if uc == nil || inbox == nil || hasher == nil {
		return nil, fmt.Errorf("%s: collection, inbox and fingerprint hasher are required", op)
	}

	return &AccountedNotificationProcessor{uc: uc, inbox: inbox, hasher: hasher}, nil
}

func (p *AccountedNotificationProcessor) Process(ctx context.Context, in CollectionAccountedNotification) error {
	const op = "repaymentbatchuc.AccountedNotificationProcessor.Process"
	if err := in.Validate(); err != nil {
		return err
	}

	payload, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("%s: marshal canonical notification: %w", op, err)
	}

	digest, err := p.hasher.Hash(string(payload))
	if err != nil {
		return fmt.Errorf("%s: hash notification: %w", op, err)
	}

	if err := digest.Validate(); err != nil {
		return err
	}

	event := model.InboxEvent{
		EventID: in.EventID.String(), EventType: CollectionAccountedEventType, EventVersion: "2",
		SourceService: installmentpaymentreconciliation.FinancialCoreSourceService,
		Payload:       payload, PayloadFingerprint: digest.String(),
		ConsumerName: model.FinancialCoreCollectionAccountedInboxConsumerName,
	}

	state, err := p.acquire(ctx, event)
	if err != nil {
		return err
	}

	switch state {
	case model.InboxAcquireAlreadyProcessed:
		return nil
	case model.InboxAcquirePermanentlyFailed, model.InboxAcquirePayloadMismatch:
		return cerr.InvalidArgument(fmt.Errorf("%s: rejected notification identity", op))
	case model.InboxAcquireNew:
	default:
		return fmt.Errorf("%s: unexpected inbox state %q", op, state)
	}

	// No remote call occurs under an inbox or monetary row lock. If a crash
	// follows monetary commit but precedes MarkProcessed, the still-received
	// event re-enters the same idempotent authoritative posting path.
	err = p.uc.ReconcileAccountedNotification(ctx, in)
	if err != nil && !cerr.IsCode(err, cerr.CodeInvalidArgument) {
		return err
	}

	if finishErr := p.finish(ctx, event, err != nil); finishErr != nil {
		// Do not quarantine a permanent mismatch until its inbox outcome
		// has committed. A database failure is retryable.
		return finishErr
	}

	return err
}

func (p *AccountedNotificationProcessor) acquire(ctx context.Context, event model.InboxEvent) (model.InboxAcquireResult, error) {
	var state model.InboxAcquireResult
	err := p.uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := p.inbox.Tx(tx)
			row, acquired, err := q.AcquireForProcessing(ctx, event, p.uc.now())
			if err != nil {
				return err
			}

			state = acquired
			if state != model.InboxAcquirePayloadMismatch {
				return nil
			}

			_, _, err = q.RecordPayloadIdentityConflict(ctx, model.InboxPayloadConflictEvent{
				InboxID: row.ID, EventID: event.EventID, SourceService: event.SourceService,
				ExistingPayloadFingerprint: row.PayloadFingerprint, IncomingPayloadFingerprint: event.PayloadFingerprint,
				IncomingPayload: event.Payload, FailureCode: paymentapplication.EventIdentityPayloadMismatchFailureCode,
			}, p.uc.now())
			return err
		})
	})

	return state, err
}

func (p *AccountedNotificationProcessor) finish(ctx context.Context, event model.InboxEvent, rejected bool) error {
	const op = "repaymentbatchuc.AccountedNotificationProcessor.finish"
	return p.uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := p.inbox.Tx(tx)
			now := p.uc.now()
			row, acquired, err := q.AcquireForProcessing(ctx, event, now)
			if err != nil {
				return err
			}

			switch acquired {
			case model.InboxAcquireAlreadyProcessed, model.InboxAcquirePermanentlyFailed:
				return nil
			case model.InboxAcquireNew:
				if rejected {
					_, err = q.MarkFailed(ctx, row.ID, "collection_notification_invalid", "notification evidence differs from authoritative observation", now, now)
					return err
				}

				_, err = q.MarkProcessed(ctx, row.ID, now, now)
				return err
			default:
				return fmt.Errorf("%s: unexpected inbox state %q", op, acquired)
			}
		})
	})
}
