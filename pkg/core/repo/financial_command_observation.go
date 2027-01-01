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
	reason := ""
	if len(row.Result) != 0 && len(observation.Result) != 0 && !FinancialCommandResultsEqual(row.Result, observation.Result) {
		reason = "different_financial_result"
	}

	for k, v := range incoming {
		if previous, exists := evidence[k]; exists && !FinancialCommandResultsEqual(previous, v) {
			reason = "different_financial_evidence"
		}
	}

	conflict := reason != "" || row.HasFinancialConflict()
	owns := row.Generation == observation.Generation && row.LeaseToken != nil && *row.LeaseToken == observation.LeaseToken
	if conflict {
		// Retain each distinct authoritative observation without altering the
		// original facts or treating a later compatible response as resolution.
		if reason == "" {
			reason = "observation_after_conflict"
		}

		if len(observation.Result) != 0 || len(incoming) != 0 {
			var observations []financialConflictObservation
			if row.HasFinancialConflict() {
				err := json.Unmarshal(row.ConflictEvidence, &observations)
				if err != nil {
					return row, false, fmt.Errorf("%s: decode conflict evidence: %w", op, err)
				}
			}

			duplicate := false
			for _, previous := range observations {
				if previous.Generation == observation.Generation && optionalFinancialJSONEqual(previous.Result, observation.Result) &&
					optionalFinancialJSONEqual(previous.Evidence, observation.Evidence) {
					duplicate = true
					break
				}
			}

			if !duplicate {
				observations = append(observations, financialConflictObservation{
					Generation: observation.Generation, DetectedAt: now.UTC(), Reason: reason,
					Result: observation.Result, Evidence: observation.Evidence,
				})
				raw, err := json.Marshal(observations)
				if err != nil {
					return row, false, err
				}

				row.ConflictEvidence = raw
			}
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

type financialConflictObservation struct {
	Generation int64           `json:"generation"`
	DetectedAt time.Time       `json:"detected_at"`
	Reason     string          `json:"reason"`
	Result     json.RawMessage `json:"result,omitempty"`
	Evidence   json.RawMessage `json:"evidence,omitempty"`
}

func optionalFinancialJSONEqual(left, right json.RawMessage) bool {
	if len(left) == 0 && len(right) == 0 {
		return true
	}

	return FinancialCommandResultsEqual(left, right)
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
