package repo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

// FinancialCommandObservation separates a dispatch's identity from its financial
// evidence. A nil Result is incomplete evidence, never a successful receipt.
type FinancialCommandObservation struct {
	CommandID   uuid.UUID
	Operation   string
	Fingerprint string
	Generation  int64
	LeaseToken  uuid.UUID
	Result      json.RawMessage
	Evidence    json.RawMessage
}

// DispatchTokensWith records the token of the generation that actually started
// an external call. The history authenticates authoritative late responses.
func DispatchTokensWith(raw json.RawMessage, generation int64, token uuid.UUID) (json.RawMessage, error) {
	tokens := map[string]uuid.UUID{}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &tokens); err != nil {
			return nil, err
		}
	}
	tokens[strconv.FormatInt(generation, 10)] = token
	return json.Marshal(tokens)
}

// ReconcileFinancialCommandObservation applies an observation to a locked
// execution row. Only a complete, compatible authoritative result can close
// another generation's lease. Incomplete/conflicting evidence never does so.
func ReconcileFinancialCommandObservation(row FinancialCommandExecution, observation FinancialCommandObservation, now time.Time) (FinancialCommandExecution, bool, error) {
	const op = "repo.ReconcileFinancialCommandObservation"
	if row.CommandID != observation.CommandID || row.Operation != observation.Operation || row.Fingerprint != observation.Fingerprint {
		return row, false, cerr.IdempotencyConflict(fmt.Errorf("%s: command identity differs", op))
	}
	var tokens map[string]uuid.UUID
	if err := json.Unmarshal(row.DispatchTokens, &tokens); err != nil {
		return row, false, fmt.Errorf("%s: decode dispatch history: %w", op, err)
	}
	if observation.Generation <= 0 || observation.Generation > row.Generation || observation.LeaseToken == uuid.Nil ||
		tokens[strconv.FormatInt(observation.Generation, 10)] != observation.LeaseToken || row.Status == FinancialCommandPending {
		return row, false, cerr.Conflict(fmt.Errorf("%s: observation does not match a dispatched generation", op))
	}
	if len(observation.Result) != 0 && !json.Valid(observation.Result) {
		return row, false, cerr.InvalidArgument(fmt.Errorf("%s: invalid financial result", op))
	}
	evidence := map[string]json.RawMessage{}
	if len(row.Evidence) != 0 {
		if err := json.Unmarshal(row.Evidence, &evidence); err != nil {
			return row, false, err
		}
	}
	incoming := map[string]json.RawMessage{}
	if len(observation.Evidence) != 0 {
		if err := json.Unmarshal(observation.Evidence, &incoming); err != nil || incoming == nil {
			return row, false, cerr.InvalidArgument(fmt.Errorf("%s: invalid financial evidence", op))
		}
	}
	conflict := len(row.Result) != 0 && len(observation.Result) != 0 && !FinancialCommandResultsEqual(row.Result, observation.Result)
	for k, v := range incoming {
		if previous, exists := evidence[k]; exists && !FinancialCommandResultsEqual(previous, v) {
			conflict = true
		}
	}
	owns := row.Generation == observation.Generation && row.LeaseToken != nil && *row.LeaseToken == observation.LeaseToken
	if conflict {
		// Preserve the first contradictory observation alongside the immutable
		// original result/evidence without overwriting either.
		if len(row.ConflictEvidence) == 0 {
			raw, err := json.Marshal(struct {
				Generation int64           `json:"generation"`
				Result     json.RawMessage `json:"result,omitempty"`
				Evidence   json.RawMessage `json:"evidence,omitempty"`
			}{observation.Generation, observation.Result, observation.Evidence})
			if err != nil {
				return row, false, err
			}
			row.ConflictEvidence = raw
		}
	} else {
		for k, v := range incoming {
			evidence[k] = v
		}
		if len(evidence) != 0 {
			raw, err := json.Marshal(evidence)
			if err != nil {
				return row, false, err
			}
			row.Evidence = raw
		}
		if len(observation.Result) != 0 {
			if len(row.Result) == 0 {
				row.Result = observation.Result
			}
			row.Status = FinancialCommandSucceeded
			row.LeaseToken, row.LeaseUntil = nil, nil
		}
	}
	if owns {
		row.LeaseToken, row.LeaseUntil = nil, nil
	}
	if now.After(row.UpdatedAt) {
		row.UpdatedAt = now.UTC()
	}
	return row, conflict, nil
}

// FinancialCommandResultsEqual compares JSON values without float64 conversion.
func FinancialCommandResultsEqual(left, right json.RawMessage) bool {
	if !json.Valid(left) || !json.Valid(right) {
		return false
	}
	if bytes.Equal(left, right) {
		return true
	}
	var a, b any
	da, db := json.NewDecoder(bytes.NewReader(left)), json.NewDecoder(bytes.NewReader(right))
	da.UseNumber()
	db.UseNumber()
	if da.Decode(&a) != nil || db.Decode(&b) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}
