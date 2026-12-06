package merchantsettlementuc

import (
	"encoding/json"
	"fmt"
)

const historyMetadataKey = "history"

// historyEntry is one append-only lifecycle fact kept in plan and commission
// metadata so cancel and refund never erase what was assessed or paid.
type historyEntry struct {
	Event                        string `json:"event"`
	At                           string `json:"at"`
	AdjustmentKey                string `json:"adjustment_key,omitempty"`
	ReasonCode                   string `json:"reason_code,omitempty"`
	RevisedGrossAmountMinor      uint64 `json:"revised_gross_amount_minor"`
	RevisedCommissionAmountMinor uint64 `json:"revised_commission_amount_minor"`
	RevisedNetAmountMinor        uint64 `json:"revised_net_amount_minor"`
	PaidAmountMinor              uint64 `json:"paid_amount_minor"`
	RecoverableAmountMinor       uint64 `json:"recoverable_amount_minor"`
	RecoverableDeltaAmountMinor  uint64 `json:"recoverable_delta_amount_minor"`
	CanceledInstallments         int    `json:"canceled_installments"`
	InFlightInstallments         int    `json:"in_flight_installments"`
}

func readHistory(raw json.RawMessage) (map[string]json.RawMessage, []historyEntry, error) {
	const op = "merchantsettlementuc.readHistory"

	fields := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, nil, fmt.Errorf("%s: decode metadata: %w", op, err)
		}
	}

	if fields == nil {
		fields = map[string]json.RawMessage{}
	}

	var history []historyEntry
	if encoded, ok := fields[historyMetadataKey]; ok {
		if err := json.Unmarshal(encoded, &history); err != nil {
			return nil, nil, fmt.Errorf("%s: decode history: %w", op, err)
		}
	}

	return fields, history, nil
}

func appendHistory(raw json.RawMessage, entry historyEntry) (json.RawMessage, error) {
	const op = "merchantsettlementuc.appendHistory"

	fields, history, err := readHistory(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	encoded, err := json.Marshal(append(history, entry))
	if err != nil {
		return nil, fmt.Errorf("%s: encode history: %w", op, err)
	}

	fields[historyMetadataKey] = encoded

	out, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("%s: encode metadata: %w", op, err)
	}

	return out, nil
}
