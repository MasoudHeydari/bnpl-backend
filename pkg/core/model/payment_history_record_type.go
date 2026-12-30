package model

// PaymentHistoryRecordType identifies the persisted source of a history row.
type PaymentHistoryRecordType string

const (
	PaymentAttemptHistoryRecordType       PaymentHistoryRecordType = "payment_attempt"
	CollectionSettlementHistoryRecordType PaymentHistoryRecordType = "collection_settlement"
)
