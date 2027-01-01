package repaymentreminderuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/notificationsms"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/shortlinkuc"
)

// displayShortURL builds the absolute https short-link URL shown in SMS text.
// Notification requires a full https payment_url. The resolver serves short
// codes under /s, shared with the shortlinkrs Host-scoped route registration.
func displayShortURL(publicHost, code string) string {
	host := strings.TrimSpace(strings.TrimSuffix(publicHost, "/"))
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	code = strings.TrimSpace(strings.TrimPrefix(code, "/"))
	return "https://" + host + shortlinkuc.PublicPathPrefix + "/" + code
}

func parseReminderID(raw string) (model.RepaymentReminderID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return model.RepaymentReminderID{}, err
	}

	return model.RepaymentReminderID(id), nil
}

// buildNotificationPayload constructs the durable Kafka JSON payload once at
// persist time. Outbox retries must republish these exact bytes; do not rebuild
// source_event_id, idempotency_key, or expires_at in the publisher.
func (uc *UseCase) buildNotificationPayload(
	_ context.Context,
	eventID string,
	idempotencyKey string,
	externalCustomerID model.ExternalCustomerID,
	decision reminderv1.NotificationDecision,
	paymentURL string,
	nowUTC time.Time,
) (eventType string, payload []byte, err error) {
	const op = "repaymentreminderuc.UseCase.buildNotificationPayload"

	// Ordinary and default notices share next-business-day-start expiry.
	// Default catch-up after 13:00 still ends at the next local midnight;
	// tightening that window would change collections catch-up semantics.
	expiresAt := notificationsms.DeliveryDeadlineForBusinessDate(decision.BusinessDate)
	if !expiresAt.After(nowUTC) {
		return "", nil, fmt.Errorf("%s: expires_at must be in the future", op)
	}

	event := notificationsms.NewCommand(notificationsms.CommandInput{
		SourceEventID:      eventID,
		IdempotencyKey:     idempotencyKey,
		NotificationType:   decision.TemplateID,
		ExternalCustomerID: externalCustomerID.String(),
		InstallmentID:      decision.InstallmentID.String(),
		PaymentURL:         paymentURL,
		ExpiresAt:          expiresAt,
	})
	if validateErr := notificationsms.ValidateCommand(event); validateErr != nil {
		return "", nil, fmt.Errorf("%s: validate notification command: %w", op, validateErr)
	}

	payload, marshalErr := json.Marshal(event)
	if marshalErr != nil {
		return "", nil, fmt.Errorf("%s: marshal notification command: %w", op, marshalErr)
	}

	return notificationsms.EventTypeCommand, payload, nil
}

func (uc *UseCase) persistNotification(
	ctx context.Context,
	customerID model.CustomerID,
	externalCustomerID model.ExternalCustomerID,
	decision reminderv1.NotificationDecision,
) (bool, error) {
	const op = "repaymentreminderuc.UseCase.persistNotification"

	idempotencyKey := reminderv1.NotificationIdempotencyKey(
		decision.InstallmentID,
		decision.ReminderType,
		decision.BusinessDate,
	)
	if decision.ReminderType == model.DefaultReminderType {
		if decision.EpisodeID == nil || decision.EpisodeID.IsZero() {
			return false, fmt.Errorf("%s: default notification requires episode id", op)
		}

		idempotencyKey = reminderv1.DefaultNotificationIdempotencyKey(
			*decision.EpisodeID,
			decision.InstallmentID,
		)
	}

	created := false
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			reminderQ := uc.repaymentReminder.Tx(tx)
			outboxQ := uc.outbox.Tx(tx)

			_, getErr := reminderQ.GetByNotificationIdempotencyKey(ctx, idempotencyKey)
			if getErr == nil {
				return nil
			}

			if !cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
				return getErr
			}

			// Discovery ran in an earlier transaction. Re-read the locked
			// installment and current payment/default facts before inserting
			// anything, so a payment that committed in between cannot still
			// produce a new SMS request.
			eligible, eligibleErr := uc.notificationStillEligible(ctx, tx, customerID, decision)
			if eligibleErr != nil {
				return eligibleErr
			}

			if !eligible {
				return nil
			}

			// ShortLink, Reminder row, and Outbox event must commit together so
			// a partial failure cannot leave an orphan redirect target or an
			// SMS request without durable delivery evidence (and vice versa).
			linkOut, linkErr := uc.shortLink.CreateOnTx(ctx, tx, shortlinkuc.CreateInput{
				DestinationURL: uc.repaymentDestination,
			})
			if linkErr != nil {
				return fmt.Errorf("%s: create short link: %w", op, linkErr)
			}

			paymentURL := displayShortURL(uc.publicHost, linkOut.ShortLink.Code)
			reminderID, idErr := parseReminderID(uc.idGenerator.Generate())
			if idErr != nil {
				return fmt.Errorf("%s: parse reminder id: %w", op, idErr)
			}

			nowUTC := uc.clock.Now().UTC()
			_, createErr := reminderQ.Create(ctx, repo.CreateRepaymentReminder{
				ID:                         reminderID,
				CustomerID:                 customerID,
				ExternalCustomerID:         externalCustomerID,
				BusinessDate:               decision.BusinessDate,
				ReminderType:               decision.ReminderType,
				PolicyVersion:              decision.PolicyVersion,
				TemplateID:                 decision.TemplateID,
				ShortLinkID:                linkOut.ShortLink.ID,
				PaymentURL:                 paymentURL,
				InstallmentIDs:             []model.InstallmentID{decision.InstallmentID},
				NotificationIdempotencyKey: idempotencyKey,
				CreatedAt:                  nowUTC,
			})
			if createErr != nil {
				if cerr.IsCode(createErr, cerr.CodeConflict) {
					return errConcurrentSemanticReminder
				}

				return createErr
			}

			eventID := uc.idGenerator.Generate()
			outboxEventType, payload, buildErr := uc.buildNotificationPayload(
				ctx,
				eventID,
				idempotencyKey,
				externalCustomerID,
				decision,
				paymentURL,
				nowUTC,
			)
			if buildErr != nil {
				return buildErr
			}

			aggregateType := "repayment_reminder"
			_, outboxErr := outboxQ.Create(ctx, repo.CreateOutboxMessage{
				Destination:   uc.notificationTopic,
				MessageKey:    externalCustomerID.String(),
				EventType:     outboxEventType,
				AggregateType: &aggregateType,
				Payload:       payload,
				CreatedAt:     nowUTC,
			})
			if outboxErr != nil {
				return outboxErr
			}

			created = true
			return nil
		})
	})
	if err != nil {
		if errors.Is(err, errConcurrentSemanticReminder) {
			return false, nil
		}

		return false, err
	}

	return created, nil
}
