package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/event/installmentpaymentreconciliation"
	"github.com/parstis/bnpl-backend/pkg/core/event/paymentapplication"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const CollectionAccountedEventType = "financial.collection-payment.accounted.v2"

var errTerminalAccountedNotification = errors.New("terminal collection notification")

// IsTerminalAccountedNotification reports only validated permanent envelope
// rejection or an Inbox outcome that successfully committed for this event.
func IsTerminalAccountedNotification(err error) bool {
	return errors.Is(err, errTerminalAccountedNotification)
}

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
		return terminalAccountedNotificationInvalid(err)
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

	state, failureCode, err := p.acquire(ctx, event)
	if err != nil {
		return err
	}

	switch state {
	case model.InboxAcquireAlreadyProcessed:
		return nil

	case model.InboxAcquirePermanentlyFailed:
		return terminalAccountedNotificationOutcome(failedAccountedNotificationCode(failureCode))

	case model.InboxAcquirePayloadMismatch:
		return terminalAccountedNotificationInvalid(fmt.Errorf("%s: rejected notification identity", op))

	case model.InboxAcquireNew:

	default:
		return fmt.Errorf("%s: unexpected inbox state %q", op, state)
	}

	// No remote call occurs under an inbox or monetary row lock. If a crash
	// follows monetary commit but precedes MarkProcessed, the still-received
	// event re-enters the same idempotent authoritative posting path.
	var disposition string
	err = p.uc.reconcileAccountedNotification(ctx, in, func(ctx context.Context, tx repo.Tx) error {
		var finishErr error
		disposition, finishErr = p.finishInTx(ctx, tx, event, collectionFinancialEvidenceConflictFailureCode)
		return finishErr
	})
	if errors.Is(err, errDurableCollectionReversalConflict) {
		// The immutable contradiction and the Inbox disposition committed
		// together. Do not expose upstream evidence in consumer logs.
		return terminalAccountedNotificationOutcome(disposition)
	}

	if err != nil && !errors.Is(err, errCollectionNotificationMismatch) {
		return err
	}

	disposition, finishErr := p.finish(ctx, event, err != nil)
	if finishErr != nil {
		// Do not quarantine a permanent mismatch until its inbox outcome
		// has committed. A database failure is retryable.
		return finishErr
	}

	// Concurrent processing of the same event must honor the first committed
	// terminal disposition, including a failure committed by another worker.
	return terminalAccountedNotificationOutcome(disposition)
}

const (
	collectionFinancialEvidenceConflictFailureCode = "collection_financial_evidence_conflict"
	collectionNotificationInvalidFailureCode       = "collection_notification_invalid"
)

func failedAccountedNotificationCode(code string) string {
	if code == "" {
		return collectionNotificationInvalidFailureCode
	}

	return code
}

func (p *AccountedNotificationProcessor) acquire(ctx context.Context, event model.InboxEvent) (model.InboxAcquireResult, string, error) {
	var state model.InboxAcquireResult
	var failureCode string
	err := p.uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := p.inbox.Tx(tx)
			row, acquired, err := q.AcquireForProcessing(ctx, event, p.uc.now())
			if err != nil {
				return err
			}

			state = acquired
			if row.FailureCode != nil {
				failureCode = *row.FailureCode
			}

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

	return state, failureCode, err
}

func (p *AccountedNotificationProcessor) finish(ctx context.Context, event model.InboxEvent, rejected bool) (string, error) {
	var failureCode string
	if rejected {
		failureCode = collectionNotificationInvalidFailureCode
	}

	var disposition string
	err := p.uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var finishErr error
			disposition, finishErr = p.finishInTx(ctx, tx, event, failureCode)
			return finishErr
		})
	})
	if err != nil {
		return "", err
	}

	return disposition, nil
}

func (p *AccountedNotificationProcessor) finishInTx(
	ctx context.Context,
	tx repo.Tx,
	event model.InboxEvent,
	failureCode string,
) (string, error) {
	const op = "repaymentbatchuc.AccountedNotificationProcessor.finishInTx"
	q := p.inbox.Tx(tx)
	now := p.uc.now()
	row, acquired, err := q.AcquireForProcessing(ctx, event, now)
	if err != nil {
		return "", err
	}

	switch acquired {
	case model.InboxAcquireAlreadyProcessed:
		return "", nil

	case model.InboxAcquirePermanentlyFailed:
		if row.FailureCode == nil {
			return collectionNotificationInvalidFailureCode, nil
		}

		return failedAccountedNotificationCode(*row.FailureCode), nil

	case model.InboxAcquireNew:
		if failureCode != "" {
			message := "notification evidence differs from authoritative observation"
			if failureCode == collectionFinancialEvidenceConflictFailureCode {
				message = "committed collection financial evidence conflict"
			}

			_, err = q.MarkFailed(
				ctx,
				row.ID,
				failureCode,
				message,
				now,
				now,
			)
			return failureCode, err
		}

		_, err = q.MarkProcessed(ctx, row.ID, now, now)
		return "", err

	default:
		return "", fmt.Errorf("%s: unexpected inbox state %q", op, acquired)
	}
}
