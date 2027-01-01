package agreementuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ErrPointCheckoutLegalEvidenceRequired means the exact documents in an offer
// no longer provide authority for a new purchase.
var ErrPointCheckoutLegalEvidenceRequired = errors.New("accepted point checkout legal evidence is required")

// PointCheckoutLegalEvidence identifies the immutable acceptance rows without
// exposing the signers, agreement documents or authorization evidence.
type PointCheckoutLegalEvidence struct {
	MasterConsentCommandID uuid.UUID
	AnnexConsentCommandID  uuid.UUID
}

// LockPointCheckoutLegalEvidence rechecks the exact stored Master and Annex
// for a new purchase, never for a replay of an existing obligation. The caller
// must hold the MerchantProfile row lock first (the legal-writer party fence)
// and supply an offer read from trusted storage. This locks Master then Annex;
// the persisted receipts are immutable, so they need no separate row locks.
// It does not activate a point, fetch any external data, or write a decision.
func (uc *UseCase) LockPointCheckoutLegalEvidence(
	ctx context.Context,
	tx repo.Tx,
	offer model.PointCheckoutOfferFreeze,
) (PointCheckoutLegalEvidence, error) {
	source := offer.Source
	if source.SessionID.IsZero() || source.CustomerID.IsZero() ||
		source.EvaluationGeneration <= 0 || source.PaymentLinkVersionID.IsZero() {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	return uc.lockPointLegalEvidence(
		ctx, tx, source.MerchantProfileID, source.AcceptancePointID, offer.Master, offer.Annex,
	)
}

// lockPointLegalEvidence shares the exact two-receipt fence with activation.
// Its caller must lock the owning Merchant profile before locking documents.
func (uc *UseCase) lockPointLegalEvidence(
	ctx context.Context,
	tx repo.Tx,
	profileID model.MerchantProfileID,
	pointID model.MerchantAcceptancePointID,
	masterDocument model.PointOfferAgreementFreeze,
	annexDocument model.PointOfferAgreementFreeze,
) (PointCheckoutLegalEvidence, error) {
	q := uc.agreements.Tx(tx)
	return uc.readPointLegalEvidence(ctx, profileID, pointID, masterDocument, annexDocument, q.LockByID, q.GetMerchantOnboardingConsent)
}

func (uc *UseCase) readPointLegalEvidence(
	ctx context.Context,
	profileID model.MerchantProfileID,
	pointID model.MerchantAcceptancePointID,
	masterDocument model.PointOfferAgreementFreeze,
	annexDocument model.PointOfferAgreementFreeze,
	readAgreement func(context.Context, model.AgreementID) (model.Agreement, error),
	readConsent func(context.Context, model.AgreementID) (model.MerchantOnboardingConsent, error),
) (PointCheckoutLegalEvidence, error) {
	const op = "agreementuc.UseCase.readPointLegalEvidence"

	if profileID.IsZero() || pointID.IsZero() || masterDocument.ID.IsZero() ||
		annexDocument.ID.IsZero() || masterDocument.ID == annexDocument.ID {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	master, err := readAgreement(ctx, masterDocument.ID)
	if err != nil {
		return PointCheckoutLegalEvidence{}, pointLegalReadError(op, "lock exact master", err)
	}

	if !matchesPointLegalDocument(master, masterDocument, profileID, model.MerchantMasterAgreementType) ||
		master.AcceptancePointID != nil || master.MasterAgreementID != nil {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	annex, err := readAgreement(ctx, annexDocument.ID)
	if err != nil {
		return PointCheckoutLegalEvidence{}, pointLegalReadError(op, "lock exact annex", err)
	}

	if !matchesPointLegalDocument(annex, annexDocument, profileID, model.AcceptancePointCommercialAnnexAgreementType) ||
		annex.AcceptancePointID == nil || *annex.AcceptancePointID != pointID ||
		annex.MasterAgreementID == nil || *annex.MasterAgreementID != master.ID {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	// Sample after both locks. Waiting for a lock may outlast validity.
	now := uc.clock.Now().UTC()
	if now.IsZero() || !master.IsEffectiveAt(now) || !annex.IsEffectiveAt(now) {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	masterID, err := exactPointConsent(ctx, readConsent, master, masterDocument, model.MerchantAcceptancePointID{}, model.AgreementID{})
	if err != nil {
		return PointCheckoutLegalEvidence{}, fmt.Errorf("%s: check master consent: %w", op, err)
	}

	annexID, err := exactPointConsent(ctx, readConsent, annex, annexDocument, pointID, master.ID)
	if err != nil {
		return PointCheckoutLegalEvidence{}, fmt.Errorf("%s: check annex consent: %w", op, err)
	}

	if masterID == annexID {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	return PointCheckoutLegalEvidence{MasterConsentCommandID: masterID, AnnexConsentCommandID: annexID}, nil
}

func pointLegalReadError(op, step string, err error) error {
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return ErrPointCheckoutLegalEvidenceRequired
	}

	return fmt.Errorf("%s: %s: %w", op, step, err)
}

func matchesPointLegalDocument(
	agreement model.Agreement,
	frozen model.PointOfferAgreementFreeze,
	merchant model.MerchantProfileID,
	kind model.AgreementType,
) bool {
	return agreement.ID == frozen.ID && agreement.AgreementType == kind &&
		agreement.PartyType == model.MerchantAgreementPartyType &&
		agreement.BusinessPartnerID == nil &&
		agreement.MerchantProfileID != nil && *agreement.MerchantProfileID == merchant &&
		!agreement.TemplateID.IsZero() && agreement.TemplateID == frozen.TemplateID &&
		agreement.TemplateVersion > 0 && agreement.TemplateVersion == frozen.TemplateVersion &&
		isPointEvidenceDigest(agreement.DocumentSHA256) && agreement.DocumentSHA256 == frozen.DocumentSHA256 &&
		agreement.DocumentStorageKey != "" && agreement.DocumentContentType == pdfContentType &&
		agreement.GoverningSince != nil && !agreement.GoverningSince.IsZero()
}

func exactPointConsent(
	ctx context.Context,
	readConsent func(context.Context, model.AgreementID) (model.MerchantOnboardingConsent, error),
	agreement model.Agreement,
	frozen model.PointOfferAgreementFreeze,
	point model.MerchantAcceptancePointID,
	master model.AgreementID,
) (uuid.UUID, error) {
	const op = "agreementuc.exactPointConsent"
	consent, err := readConsent(ctx, agreement.ID)
	if err != nil {
		return uuid.Nil, pointLegalReadError(op, "read immutable agreement consent", err)
	}

	if agreement.RequiredAcceptanceCount != 1 || consent.CommandID == uuid.Nil ||
		consent.Agreement != frozen || consent.MerchantProfileID != *agreement.MerchantProfileID ||
		consent.AcceptancePointID != point || consent.MasterAgreementID != master ||
		consent.Tenant.IsZero() || consent.Context.IsZero() || consent.AcknowledgedAt.IsZero() ||
		consent.AcknowledgedAt.Before(agreement.CreatedAt) || consent.AcknowledgedAt.After(*agreement.GoverningSince) {
		return uuid.Nil, ErrPointCheckoutLegalEvidenceRequired
	}

	party, err := agreement.PointContractingParty(consent.Actor)
	if err != nil || party.Counterparty.MerchantLegal.VerifiedAt.After(consent.AcknowledgedAt) ||
		(party.Counterparty.MerchantLegal.ValidUntil != nil && !consent.AcknowledgedAt.Before(*party.Counterparty.MerchantLegal.ValidUntil)) {
		return uuid.Nil, ErrPointCheckoutLegalEvidenceRequired
	}

	return consent.CommandID, nil
}

func isPointEvidenceDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return false
	}

	return len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}
