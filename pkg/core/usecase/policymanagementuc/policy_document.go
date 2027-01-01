package policymanagementuc

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

type VersionInput struct {
	CommandID        uuid.UUID       `json:"command_id,omitempty"`
	ID               uuid.UUID       `json:"id"`
	Version          int             `json:"version"`
	Configuration    json.RawMessage `json:"configuration"`
	Conditions       json.RawMessage `json:"conditions"`
	ExpectedRevision int             `json:"expected_revision,omitempty"`
}

func canonical(raw json.RawMessage) string {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return ""
	}

	b, _ := json.Marshal(v)
	return string(b)
}

func normalizeConditions(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}

	return raw
}

func validReason(reason string) bool { return strings.TrimSpace(reason) != "" && len(reason) <= 512 }
