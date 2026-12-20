package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// SigningScope is a versioned legal grant, not RBAC or an unstructured title.
// A nil financial cap explicitly means uncapped in the recorded currency.
type SigningScope struct {
	Version        int           `json:"version"`
	AgreementType  AgreementType `json:"agreement_type"`
	Currency       Currency      `json:"currency,omitempty"`
	MaxAmountMinor *uint64       `json:"max_amount_minor,omitempty"`
	// Zero imposes no extra signer-count condition. A nonzero value is the
	// minimum distinct signers that the issued agreement must require.
	MinimumSigners int `json:"minimum_signers,omitempty"`
}

// Keep the internal point grant off the existing administration API schema.
type signingScopeJSON SigningScope

type pointSigningScopeJSON struct {
	signingScopeJSON
	AcceptancePointID *MerchantAcceptancePointID `json:"acceptance_point_id,omitempty"`
}

// UnmarshalJSON rejects unknown and duplicate scope properties rather than
// silently broadening a legal grant when an unsupported restriction is sent.
func (s *SigningScope) UnmarshalJSON(raw []byte) error {
	if err := checkSigningScopeKeys(raw, false); err != nil {
		return err
	}

	var parsed signingScopeJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("%w: invalid scope field", ErrInvalidSigningAuthority)
	}

	*s = SigningScope(parsed)
	return nil
}

func checkSigningScopeKeys(raw []byte, pointAllowed bool) error {
	keys := json.NewDecoder(bytes.NewReader(raw))
	opening, err := keys.Token()
	if err != nil || opening != json.Delim('{') {
		return fmt.Errorf("%w: signing scope must be an object", ErrInvalidSigningAuthority)
	}

	seen := map[string]bool{}
	for keys.More() {
		token, err := keys.Token()
		if err != nil {
			return fmt.Errorf("%w: invalid scope key", ErrInvalidSigningAuthority)
		}

		key, ok := token.(string)
		if !ok || seen[key] {
			return fmt.Errorf("%w: duplicate or invalid scope key", ErrInvalidSigningAuthority)
		}

		switch key {
		case "version", "agreement_type", "currency", "max_amount_minor", "minimum_signers":

		case "acceptance_point_id":
			if !pointAllowed {
				return fmt.Errorf("%w: point scope is not supported on this path", ErrInvalidSigningAuthority)
			}

		default:
			return fmt.Errorf("%w: unsupported scope key", ErrInvalidSigningAuthority)
		}

		seen[key] = true
		var value json.RawMessage
		if err := keys.Decode(&value); err != nil {
			return fmt.Errorf("%w: invalid scope value", ErrInvalidSigningAuthority)
		}

		if key == "acceptance_point_id" && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("%w: an explicit point scope requires a point ID", ErrInvalidSigningAuthority)
		}
	}

	return nil
}

// Validate checks the structure and exact permitted legal agreement kind.
func (s SigningScope) Validate(party AgreementPartyType) error {
	if !s.validVersionAndThreshold() {
		return fmt.Errorf("%w: unsupported scope version or signing threshold", ErrInvalidSigningAuthority)
	}

	switch s.AgreementType {
	case MerchantCooperationAgreementType:
		if party == MerchantAgreementPartyType && s.Currency == "" && s.MaxAmountMinor == nil {
			return nil
		}

	case OrganizationalCreditGuaranteeAgreementType:
		if party == BusinessPartnerAgreementPartyType && s.Currency.IsValid() &&
			(s.MaxAmountMinor == nil || *s.MaxAmountMinor > 0) {
			return nil
		}
	}

	return fmt.Errorf("%w: agreement type and financial scope do not match party", ErrInvalidSigningAuthority)
}

// EvaluatedScope parses only recognized scope versions and restrictions.
func (a SigningAuthority) EvaluatedScope() (SigningScope, error) {
	var scope SigningScope
	decoder := json.NewDecoder(bytes.NewReader(a.Scope))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&scope); err != nil {
		return SigningScope{}, fmt.Errorf("%w: unknown or malformed signing scope", ErrInvalidSigningAuthority)
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		return SigningScope{}, fmt.Errorf("%w: ambiguous signing scope", ErrInvalidSigningAuthority)
	}

	if err := scope.Validate(a.PartyType); err != nil {
		return SigningScope{}, err
	}

	return scope, nil
}

func (s SigningScope) validVersionAndThreshold() bool {
	return s.Version == 1 && s.MinimumSigners >= 0 && s.MinimumSigners <= 20
}

// HasVerifiedEvidence requires the recorded source, review and immutable
// content-addressed reference to the exact supporting version.
func (a SigningAuthority) HasVerifiedEvidence() bool {
	return a.SubmittedBy != nil && !a.SubmittedBy.IsZero() &&
		a.ValidatedBy != nil && !a.ValidatedBy.IsZero() && a.ValidatedAt != nil && !a.ValidatedAt.IsZero() &&
		a.ReviewedBy != nil && !a.ReviewedBy.IsZero() && a.ReviewedAt != nil &&
		*a.ReviewedBy != *a.SubmittedBy && *a.ReviewedBy != *a.ValidatedBy &&
		!a.ReviewedAt.Before(*a.ValidatedAt) &&
		agreementSHA256Pattern.MatchString(a.EvidenceSHA256) &&
		a.EvidenceStorageKey == SigningAuthorityEvidenceKey(a.EvidenceSHA256) &&
		strings.TrimSpace(a.EvidenceSource) != "" && strings.TrimSpace(a.EvidenceReference) != ""
}

// SigningAuthorityEvidenceKey returns the private content-addressed locator.
func SigningAuthorityEvidenceKey(digest string) string {
	return "signing-authority-evidence/sha256/" + digest
}

// CanSign evaluates the exact agreement. Unknown, unverified and legacy
// scopes never grant new signing power, regardless of permission.
func (a SigningAuthority) CanSign(subject SubjectID, agreement Agreement, at time.Time) bool {
	var matches bool
	switch agreement.PartyType {
	case MerchantAgreementPartyType:
		matches = agreement.MerchantProfileID != nil && a.CoversParty(agreement.PartyType, agreement.MerchantProfileID.UUID())

	case BusinessPartnerAgreementPartyType:
		matches = agreement.BusinessPartnerID != nil && a.CoversParty(agreement.PartyType, agreement.BusinessPartnerID.UUID())
	}

	if !matches || !a.hasCurrentSigningProof(subject, at) {
		return false
	}

	scope, err := a.EvaluatedScope()
	if err != nil || scope.AgreementType != agreement.AgreementType ||
		agreement.RequiredAcceptanceCount < scope.MinimumSigners {
		return false
	}

	if scope.AgreementType == OrganizationalCreditGuaranteeAgreementType {
		return agreement.GuaranteedLimitMinor > 0 && scope.Currency == agreement.GuaranteedLimitCurrency &&
			(scope.MaxAmountMinor == nil || agreement.GuaranteedLimitMinor <= *scope.MaxAmountMinor)
	}

	return agreement.GuaranteedLimitMinor == 0
}

// CanSignPointAgreement checks an explicitly approved Merchant Master or
// exact-point Annex grant. An existing cooperation grant grants neither.
// This does not open the issuance, authority submission, or acceptance path.
func (a SigningAuthority) CanSignPointAgreement(subject SubjectID, agreement Agreement, at time.Time) bool {
	if subject.IsZero() || agreement.ID.IsZero() || !agreement.AgreementType.IsMerchantOnboardingV1() ||
		agreement.PartyType != MerchantAgreementPartyType || agreement.MerchantProfileID == nil ||
		agreement.MerchantProfileID.IsZero() || agreement.BusinessPartnerID != nil ||
		!a.CoversParty(MerchantAgreementPartyType, agreement.MerchantProfileID.UUID()) ||
		!a.hasCurrentSigningProof(subject, at) || agreement.validateOnboardingScope() != nil ||
		agreement.GuaranteedLimitMinor != 0 || agreement.RequiredAcceptanceCount < 1 {
		return false
	}

	if err := checkSigningScopeKeys(a.Scope, true); err != nil {
		return false
	}

	var scope pointSigningScopeJSON
	err := json.Unmarshal(a.Scope, &scope)
	if err != nil || !SigningScope(scope.signingScopeJSON).validVersionAndThreshold() || scope.AgreementType != agreement.AgreementType ||
		scope.Currency != "" || scope.MaxAmountMinor != nil ||
		agreement.RequiredAcceptanceCount < scope.MinimumSigners {
		return false
	}

	if agreement.AgreementType == MerchantMasterAgreementType {
		return scope.AcceptancePointID == nil
	}

	return scope.AcceptancePointID != nil && !scope.AcceptancePointID.IsZero() &&
		*scope.AcceptancePointID == *agreement.AcceptancePointID
}

func (a SigningAuthority) hasCurrentSigningProof(subject SubjectID, at time.Time) bool {
	return a.SubjectID == subject && a.IsValidAt(at) && a.HasVerifiedEvidence() && !at.Before(*a.ReviewedAt)
}
