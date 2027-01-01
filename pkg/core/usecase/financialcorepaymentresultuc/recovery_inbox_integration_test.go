//go:build development && integration

package financialcorepaymentresultuc

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLCheckoutRecoveryInboxDoesNotCollideAcrossPollTimes(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "run with the disposable PostgreSQL integration harness")
	conf, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	conf.ConnConfig.RuntimeParams["search_path"] = "bnpl,pg_catalog"
	pool, err := postgres.NewPool(ctx, conf)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	uc := &UseCase{fingerprintHasher: testFingerprintHasher()}
	inbox := inboxrp.New()
	purpose := model.CheckoutFirstInstallmentFinancialCorePaymentPurpose
	now := time.Now().UTC()
	input := ProcessInput{
		EventID:         paymentStatusRecoveryEventID(model.PaymentAttemptID(uuid.New()), 1),
		EventType:       PaymentStatusRecoveryEventType,
		EventVersion:    paymentStatusRecoveryEventVersion,
		SourceService:   PaymentStatusRecoverySourceService,
		PaymentIntentID: uuid.NewString(),
		PaymentStatus:   model.SucceededFinancialPaymentResultStatus,
		PaidAmountMinor: 100,
		Currency:        model.IRRCurrency,
		PaidAt:          now,
		EventOccurredAt: now,
		RawPayload:      json.RawMessage(`{"recovered_at":"first poll"}`),
	}
	var saved model.InboxID
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			inboxQ := inbox.Tx(tx)
			acquired, err := uc.acquireInboxEvent(
				ctx,
				inboxQ,
				input,
				purpose,
				nil,
				nil,
				nil,
				nil,
				now,
			)
			if err != nil {
				return err
			}

			require.Equal(t, model.InboxAcquireNew, acquired.Result)
			saved = acquired.Row.ID
			_, err = inboxQ.MarkProcessed(ctx, saved, now, now)

			return err
		})
	})
	require.NoError(t, err)
	input.EventOccurredAt = now.Add(time.Minute)
	input.RawPayload = json.RawMessage(`{"recovered_at":"same generation after restart"}`)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			inboxQ := inbox.Tx(tx)
			replay, err := uc.acquireInboxEvent(
				ctx,
				inboxQ,
				input,
				purpose,
				nil,
				nil,
				nil,
				nil,
				input.EventOccurredAt,
			)
			if err != nil {
				return err
			}

			require.Equal(t, model.InboxAcquireAlreadyProcessed, replay.Result)
			require.Equal(t, saved, replay.Row.ID)
			input.PaidAmountMinor++
			conflict, err := uc.acquireInboxEvent(
				ctx,
				inboxQ,
				input,
				purpose,
				nil,
				nil,
				nil,
				nil,
				input.EventOccurredAt,
			)
			if err != nil {
				return err
			}

			require.Equal(t, model.InboxAcquirePayloadMismatch, conflict.Result)
			require.Equal(t, saved, conflict.Row.ID)

			return nil
		})
	})
	require.NoError(t, err)
}

func TestPostgreSQLCheckoutRecoveryMatchesOnlyExactLegacyInboxFingerprint(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "run with the disposable PostgreSQL integration harness")
	conf, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	conf.ConnConfig.RuntimeParams["search_path"] = "bnpl,pg_catalog"
	pool, err := postgres.NewPool(ctx, conf)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	uc := &UseCase{fingerprintHasher: testFingerprintHasher()}
	inbox := inboxrp.New()
	purpose := model.CheckoutFirstInstallmentFinancialCorePaymentPurpose
	now := time.Now().UTC()
	attemptID := model.PaymentAttemptID(uuid.New())
	intent := uuid.NewString()
	eventID := paymentStatusRecoveryEventID(attemptID, 1)
	payload, err := json.Marshal(map[string]any{
		"event_id":            eventID,
		"event_type":          PaymentStatusRecoveryEventType,
		"payment_attempt_id":  attemptID.String(),
		"payment_intent_id":   intent,
		"purpose":             string(purpose),
		"recovery_generation": 1,
		"recovered_at":        now.Format(time.RFC3339Nano),
	})
	require.NoError(t, err)
	input := ProcessInput{
		EventID:         eventID,
		EventType:       PaymentStatusRecoveryEventType,
		EventVersion:    paymentStatusRecoveryEventVersion,
		SourceService:   PaymentStatusRecoverySourceService,
		PaymentIntentID: intent,
		PaymentStatus:   model.FailedFinancialPaymentResultStatus,
		EventOccurredAt: now,
		RawPayload:      payload,
	}
	legacy, err := uc.paymentResultFingerprint(input, purpose, true)
	require.NoError(t, err)

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			inboxQ := inbox.Tx(tx)
			row, result, err := inboxQ.AcquireForProcessing(ctx, model.InboxEvent{
				EventID:            input.EventID,
				EventType:          input.EventType,
				EventVersion:       input.EventVersion,
				SourceService:      input.SourceService,
				Payload:            payload,
				PayloadFingerprint: legacy,
				ConsumerName:       model.FinancialCorePaymentResultInboxConsumerName,
			}, now)
			if err != nil {
				return err
			}

			require.Equal(t, model.InboxAcquireNew, result)
			if _, err := inboxQ.MarkProcessed(ctx, row.ID, now, now); err != nil {
				return err
			}

			input.EventOccurredAt = now.Add(time.Minute)
			exact, err := uc.acquireInboxEvent(
				ctx,
				inboxQ,
				input,
				purpose,
				nil,
				nil,
				nil,
				nil,
				input.EventOccurredAt,
			)
			if err != nil {
				return err
			}

			require.Equal(t, model.InboxAcquireAlreadyProcessed, exact.Result)
			require.Equal(t, row.ID, exact.Row.ID)
			require.Equal(t, legacy, exact.Row.PayloadFingerprint)

			input.PaymentStatus = model.CanceledFinancialPaymentResultStatus
			changed, err := uc.acquireInboxEvent(
				ctx,
				inboxQ,
				input,
				purpose,
				nil,
				nil,
				nil,
				nil,
				input.EventOccurredAt,
			)
			if err != nil {
				return err
			}

			require.Equal(t, model.InboxAcquirePayloadMismatch, changed.Result)
			require.Equal(t, row.ID, changed.Row.ID)

			return nil
		})
	})
	require.NoError(t, err)
}
