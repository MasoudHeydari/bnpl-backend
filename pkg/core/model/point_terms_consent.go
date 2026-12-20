package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrPointTermsConsentRequired rejects missing consent or a mismatched document.
var ErrPointTermsConsentRequired = errors.New("explicit consent to the exact point agreement is required")

// PointTermsAcknowledgment is what the client saw and explicitly accepted.
// The actor, workspace and time must never come from the client.
type PointTermsAcknowledgment struct {
	Accepted        bool
	AgreementID     AgreementID
	TemplateID      AgreementTemplateID
	TemplateVersion int
	DocumentSHA256  string
}

// PointTermsConsentDraft is the narrow BNPL evidence for an acknowledgment.
// It is not a legal receipt until persisted by the authorized consent writer.
type PointTermsConsentDraft struct {
	Agreement         PointOfferAgreementFreeze
	MerchantProfileID MerchantProfileID
	AcceptancePointID MerchantAcceptancePointID
	MasterAgreementID AgreementID
	Actor             SubjectID
	AcknowledgedAt    time.Time
}

// MerchantMasterConsent is the append-only acknowledgment of an issued
// Merchant Master. It is not a formal signature and does not activate terms.
type MerchantMasterConsent struct {
	CommandID         uuid.UUID
	Agreement         PointOfferAgreementFreeze
	MerchantProfileID MerchantProfileID
	Actor             SubjectID
	Tenant            TenantID
	Context           ContextID
	AcknowledgedAt    time.Time
}

// PreparePointTermsConsent binds an explicit acknowledgment to the exact
// issued version, using actor and profile already established by BNPL's
// verified workspace authorization. For an Annex, the caller must lock and
// supply the persisted point and its current governing Master in the same
// transaction. This does not require a separate formal Signing Authority,
// persist a receipt, activate the agreement, or grant checkout admission.
func (a Agreement) PreparePointTermsConsent(
	ack PointTermsAcknowledgment,
	authorizedProfile MerchantProfileID,
	actor SubjectID,
	at time.Time,
	point *MerchantAcceptancePoint,
	master *Agreement,
) (PointTermsConsentDraft, error) {
	stored := freezePointOfferAgreement(a)
	if !ack.Accepted || !a.AgreementType.IsMerchantOnboardingV1() ||
		a.PartyType != MerchantAgreementPartyType || a.BusinessPartnerID != nil ||
		a.MerchantProfileID == nil || authorizedProfile.IsZero() || *a.MerchantProfileID != authorizedProfile ||
		actor.IsZero() || at.IsZero() || a.CreatedAt.IsZero() || at.Before(a.CreatedAt) ||
		a.Status != PendingAcceptanceAgreementStatus || a.GoverningSince != nil || a.SupersededAt != nil ||
		(a.ValidFrom != nil && at.Before(*a.ValidFrom)) || (a.ValidTo != nil && !at.Before(*a.ValidTo)) ||
		a.DocumentStorageKey == "" || a.DocumentContentType != "application/pdf" ||
		!stored.valid() || stored != (PointOfferAgreementFreeze{
		ID: ack.AgreementID, TemplateID: ack.TemplateID, TemplateVersion: ack.TemplateVersion, DocumentSHA256: ack.DocumentSHA256,
	}) || a.validateOnboardingScope() != nil {
		return PointTermsConsentDraft{}, ErrPointTermsConsentRequired
	}

	draft := PointTermsConsentDraft{
		Agreement: stored, MerchantProfileID: authorizedProfile, Actor: actor, AcknowledgedAt: at.UTC(),
	}
	if a.AgreementType == MerchantMasterAgreementType {
		if point != nil || master != nil {
			return PointTermsConsentDraft{}, ErrPointTermsConsentRequired
		}

		return draft, nil
	}

	if point == nil || master == nil || !freezePointOfferAgreement(*master).valid() ||
		a.ValidateAnnexAuthorityAt(*point, *master, at) != nil {
		return PointTermsConsentDraft{}, ErrPointTermsConsentRequired
	}

	draft.AcceptancePointID = point.ID
	draft.MasterAgreementID = master.ID
	return draft, nil
}
