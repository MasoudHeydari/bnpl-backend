package agreementuc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// renderData is the data a template body is rendered with. Party and Terms
// are the frozen snapshots; templates address them as {{.Party.name}}.
type renderData struct {
	AgreementType           string
	AgreementID             string
	ChangeKind              string
	PredecessorID           string
	TemplateCode            string
	TemplateVersion         int
	Party                   map[string]any
	Terms                   map[string]any
	GuaranteedLimitMinor    uint64
	GuaranteedLimitCurrency string
	ValidFrom               string
	ValidTo                 string
	RequiredAcceptanceCount int
	GeneratedAt             string
}

// renderAgreementHTML renders a published template body with the agreement
// facts. A reference to a missing snapshot key fails the render instead of
// silently producing a blank legal field.
func renderAgreementHTML(
	op string,
	templateRow model.AgreementTemplate,
	version model.AgreementTemplateVersion,
	agreement model.Agreement,
	now time.Time,
) (string, error) {
	party, err := decodeSnapshot(agreement.PartySnapshot)
	if err != nil {
		return "", cerr.InvalidArgument(fmt.Errorf("%s: party snapshot: %w", op, err))
	}

	terms, err := decodeSnapshot(agreement.TermsSnapshot)
	if err != nil {
		return "", cerr.InvalidArgument(fmt.Errorf("%s: terms snapshot: %w", op, err))
	}

	parsed, err := template.New("agreement").Option("missingkey=error").Parse(version.HTMLBody)
	if err != nil {
		return "", fmt.Errorf("%s: parse template: %w", op, err)
	}

	data := renderData{
		AgreementType:           agreement.AgreementType.String(),
		AgreementID:             agreement.ID.String(),
		ChangeKind:              string(agreement.ChangeKind),
		TemplateCode:            templateRow.Code,
		TemplateVersion:         version.Version,
		Party:                   party,
		Terms:                   terms,
		GuaranteedLimitMinor:    agreement.GuaranteedLimitMinor,
		GuaranteedLimitCurrency: agreement.GuaranteedLimitCurrency.String(),
		ValidFrom:               formatOptionalTime(agreement.ValidFrom),
		ValidTo:                 formatOptionalTime(agreement.ValidTo),
		RequiredAcceptanceCount: agreement.RequiredAcceptanceCount,
		GeneratedAt:             now.UTC().Format(time.RFC3339),
	}

	if agreement.PredecessorID != nil {
		data.PredecessorID = agreement.PredecessorID.String()
	}

	var out bytes.Buffer

	err = parsed.Execute(&out, data)
	if err != nil {
		return "", cerr.InvalidArgument(fmt.Errorf("%s: execute template: %w", op, err))
	}

	return appendAuthoritativeAnnex(out.String(), agreement, data)
}

// decodeSnapshot decodes a snapshot JSON object. An empty snapshot is an
// empty object.
func decodeSnapshot(raw json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var out map[string]any

	err := decoder.Decode(&out)
	if err != nil {
		return nil, fmt.Errorf("snapshot must be a JSON object: %w", err)
	}

	if out == nil {
		return map[string]any{}, nil
	}

	return out, nil
}

func formatOptionalTime(at *time.Time) string {
	if at == nil {
		return ""
	}

	return at.UTC().Format(time.RFC3339)
}

// snapshotOrEmpty returns the snapshot or an empty JSON object.
func snapshotOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return json.RawMessage(`{}`)
	}

	return raw
}
