package grpc

import (
	"fmt"

	collectionpb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func parseCollectionSepMode(mode collectionpb.CollectionSepRetryMode) model.SepRetryMode {
	switch mode {
	case collectionpb.CollectionSepRetryMode_COLLECTION_SEP_RETRY_MODE_NEVER_DISPATCHED:
		return model.SepRetryNeverDispatched
	case collectionpb.CollectionSepRetryMode_COLLECTION_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW:
		return model.SepRetryUnresolvedAfterWindow
	default:
		return ""
	}
}

func parseCollectionHistoricalIntentStatus(status collectionpb.CollectionHistoricalIntentStatus) external.HistoricalIntentStatus {
	switch status {
	case collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_CREATED:
		return external.HistoricalIntentCreated
	case collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_PROCESSING:
		return external.HistoricalIntentProcessing
	case collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_SUCCEEDED:
		return external.HistoricalIntentSucceeded
	case collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_FAILED:
		return external.HistoricalIntentFailed
	case collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_CANCELLED:
		return external.HistoricalIntentCanceled
	case collectionpb.CollectionHistoricalIntentStatus_COLLECTION_HISTORICAL_INTENT_STATUS_EXPIRED:
		return external.HistoricalIntentExpired
	default:
		return ""
	}
}

func parseCollectionHistoricalAttemptStatus(status collectionpb.CollectionHistoricalAttemptStatus) external.HistoricalAttemptStatus {
	switch status {
	case collectionpb.CollectionHistoricalAttemptStatus_COLLECTION_HISTORICAL_ATTEMPT_STATUS_STARTED:
		return external.HistoricalAttemptStarted
	case collectionpb.CollectionHistoricalAttemptStatus_COLLECTION_HISTORICAL_ATTEMPT_STATUS_SUCCEEDED:
		return external.HistoricalAttemptSucceeded
	case collectionpb.CollectionHistoricalAttemptStatus_COLLECTION_HISTORICAL_ATTEMPT_STATUS_FAILED:
		return external.HistoricalAttemptFailed
	case collectionpb.CollectionHistoricalAttemptStatus_COLLECTION_HISTORICAL_ATTEMPT_STATUS_CANCELLED:
		return external.HistoricalAttemptCanceled
	default:
		return ""
	}
}

func parseCollectionReversals(response *collectionpb.CollectionPaymentStatusResponse, result *external.Result) error {
	const op = "collectionpayment/grpc.parseCollectionReversals"
	for _, raw := range response.GetBankReversals() {
		if raw == nil || raw.GetAmount() == nil || raw.GetAmount().GetAmountMinor() <= 0 ||
			raw.GetObservedAt() == nil || raw.GetObservedAt().CheckValid() != nil {
			return fmt.Errorf("%s: incomplete FC reversal evidence", op)
		}

		reversal := external.BankReversalEvidence{
			ReversalID: raw.GetReversalId(), PaymentAttemptID: raw.GetPaymentAttemptId(),
			ProviderEvidenceReference: raw.GetProviderEvidenceReference(),
			AmountMinor:               uint64(raw.GetAmount().GetAmountMinor()), Currency: model.Currency(raw.GetAmount().GetCurrency()),
			ObservedAt: raw.GetObservedAt().AsTime().UTC(), PostingOutcome: parsePosting(raw.GetPostingOutcome()),
		}
		if occurred := raw.GetProviderOccurredAt(); occurred != nil {
			if err := occurred.CheckValid(); err != nil {
				return fmt.Errorf("%s: invalid FC reversal occurrence time: %w", op, err)
			}

			at := occurred.AsTime().UTC()
			reversal.ProviderOccurredAt = &at
		}

		if err := reversal.Validate(result.AcceptedSnapshot.Currency); err != nil {
			return err
		}

		result.BankReversals = append(result.BankReversals, reversal)
	}

	return nil
}

func parseCollectionV10Evidence(response *collectionpb.CollectionPaymentStatusResponse, result *external.Result) error {
	const op = "collectionpayment/grpc.parseCollectionV10Evidence"
	if err := parseCollectionReversals(response, result); err != nil {
		return err
	}

	if raw := response.GetReservationReleasedAt(); raw != nil {
		if err := raw.CheckValid(); err != nil {
			return fmt.Errorf("%s: invalid reservation release time: %w", op, err)
		}
		at := raw.AsTime().UTC()
		result.ReservationReleasedAt = &at
	}
	if result.Status == external.Released && (result.ReservationReleasedAt == nil ||
		result.ProviderOutcome != external.ProviderNotStarted || result.PostingOutcome != external.NotPosted ||
		result.PaymentIntentID != "" || result.PaymentAttemptID != "" || result.PaymentSessionID != "" || result.PaymentLink != "" ||
		response.GetSepRetryLineage() != nil || response.GetReceiptFirstAccounting() != nil || len(result.PostedAllocations) != 0 || result.HasReversalEvidence()) {
		return fmt.Errorf("%s: released reservation lacks conclusive unstarted evidence", op)
	}

	if raw := response.GetSepRetryLineage(); raw != nil {
		lineage := external.SepRetryLineage{
			AdmissionID: raw.GetAdmissionId(), PreviousPaymentIntentID: raw.GetPreviousPaymentIntentId(),
			PreviousPaymentAttemptID: raw.GetPreviousPaymentAttemptId(), Mode: parseCollectionSepMode(raw.GetRetryMode()),
			ReplacementPaymentIntentID: raw.ReplacementPaymentIntentId, ReplacementPaymentAttemptID: raw.ReplacementPaymentAttemptId,
			ReplacementPaymentSessionID: raw.ReplacementPaymentSessionId, PredecessorCollected: raw.GetPredecessorCollected(),
		}
		if err := lineage.Validate(); err != nil {
			return err
		}
		result.SepRetryLineage = &lineage
	}
	if raw := response.GetReceiptFirstAccounting(); raw != nil {
		if raw.GetAccountedAt() == nil {
			return fmt.Errorf("%s: missing authoritative accounting time", op)
		}
		if err := raw.GetAccountedAt().CheckValid(); err != nil {
			return fmt.Errorf("%s: invalid accounting time: %w", op, err)
		}
		receipt := external.ReceiptFirstAccounting{
			ReceiptID: raw.GetReceiptId(), AppliedPaymentIntentID: raw.GetAppliedPaymentIntentId(), AppliedPaymentAttemptID: raw.GetAppliedPaymentAttemptId(),
			AccountedAt:             raw.GetAccountedAt().AsTime().UTC(),
			HistoricalIntentStatus:  parseCollectionHistoricalIntentStatus(raw.GetHistoricalIntentStatus()),
			HistoricalAttemptStatus: parseCollectionHistoricalAttemptStatus(raw.GetHistoricalAttemptStatus()),
		}
		if err := receipt.Validate(); err != nil {
			return err
		}
		result.ReceiptFirstAccounting = &receipt
	}
	return nil
}
