package agreementuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	MasterAcceptanceIDs []model.AgreementAcceptanceID
	AnnexAcceptanceIDs  []model.AgreementAcceptanceID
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
	const op = "agreementuc.UseCase.LockPointCheckoutLegalEvidence"
	source := offer.Source
	if source.SessionID.IsZero() || source.CustomerID.IsZero() ||
		source.EvaluationGeneration <= 0 || source.MerchantProfileID.IsZero() ||
		source.AcceptancePointID.IsZero() || source.PaymentLinkVersionID.IsZero() ||
		offer.Master.ID.IsZero() || offer.Annex.ID.IsZero() || offer.Master.ID == offer.Annex.ID {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	agreementsQ := uc.agreements.Tx(tx)
	master, err := agreementsQ.LockByID(ctx, offer.Master.ID)
	if err != nil {
		return PointCheckoutLegalEvidence{}, pointLegalReadError(op, "lock exact master", err)
	}

	if !matchesPointLegalDocument(master, offer.Master, source.MerchantProfileID, model.MerchantMasterAgreementType) ||
		master.AcceptancePointID != nil || master.MasterAgreementID != nil {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	annex, err := agreementsQ.LockByID(ctx, offer.Annex.ID)
	if err != nil {
		return PointCheckoutLegalEvidence{}, pointLegalReadError(op, "lock exact annex", err)
	}

	if !matchesPointLegalDocument(annex, offer.Annex, source.MerchantProfileID, model.AcceptancePointCommercialAnnexAgreementType) ||
		annex.AcceptancePointID == nil || *annex.AcceptancePointID != source.AcceptancePointID ||
		annex.MasterAgreementID == nil || *annex.MasterAgreementID != master.ID {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	// Sample after both locks. Waiting for a lock may outlast validity.
	now := uc.clock.Now().UTC()
	if now.IsZero() || !master.IsEffectiveAt(now) || !annex.IsEffectiveAt(now) {
		return PointCheckoutLegalEvidence{}, ErrPointCheckoutLegalEvidenceRequired
	}

	masterIDs, err := exactPointAcceptanceIDs(ctx, agreementsQ, master)
	if err != nil {
		return PointCheckoutLegalEvidence{}, fmt.Errorf("%s: check master acceptances: %w", op, err)
	}

	annexIDs, err := exactPointAcceptanceIDs(ctx, agreementsQ, annex)
	if err != nil {
		return PointCheckoutLegalEvidence{}, fmt.Errorf("%s: check annex acceptances: %w", op, err)
	}

	return PointCheckoutLegalEvidence{MasterAcceptanceIDs: masterIDs, AnnexAcceptanceIDs: annexIDs}, nil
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

func exactPointAcceptanceIDs(
	ctx context.Context,
	agreementsQ repo.AgreementTxQueryer,
	agreement model.Agreement,
) ([]model.AgreementAcceptanceID, error) {
	const op = "agreementuc.exactPointAcceptanceIDs"
	acceptances, err := agreementsQ.ListAcceptances(ctx, agreement.ID)
	if err != nil {
		return nil, pointLegalReadError(op, "read immutable acceptances", err)
	}

	ids := make([]model.AgreementAcceptanceID, 0, len(acceptances))
	signers := make(map[model.SubjectID]struct{}, len(acceptances))
	for _, acceptance := range acceptances {
		if !isExactPointAcceptance(agreement, acceptance) {
			return nil, ErrPointCheckoutLegalEvidenceRequired
		}

		if _, seen := signers[acceptance.SignerSubjectID]; seen {
			return nil, ErrPointCheckoutLegalEvidenceRequired
		}

		signers[acceptance.SignerSubjectID] = struct{}{}
		ids = append(ids, acceptance.ID)
	}

	if agreement.RequiredAcceptanceCount < 1 || len(ids) < agreement.RequiredAcceptanceCount {
		return nil, ErrPointCheckoutLegalEvidenceRequired
	}

	return ids, nil
}

func isExactPointAcceptance(agreement model.Agreement, acceptance model.AgreementAcceptance) bool {
	if acceptance.ID.IsZero() || acceptance.Validate() != nil ||
		acceptance.AgreementID != agreement.ID || acceptance.DocumentSHA256 != agreement.DocumentSHA256 ||
		acceptance.TemplateVersion != agreement.TemplateVersion ||
		acceptance.AcceptedAt.Before(agreement.CreatedAt) || acceptance.AcceptedAt.After(*agreement.GoverningSince) {
		return false
	}

	// Check the acknowledgment as recorded at signing. A later change of
	// signing authority must not retroactively annul a valid receipt.
	var evidence acceptanceEvidence
	err := json.Unmarshal(acceptance.Evidence, &evidence)
	if err != nil {
		return false
	}

	return evidence.Version == 1 && evidence.AuthSource == acceptanceAuthSourceTrustedGateway &&
		evidence.Actor == acceptance.SignerSubjectID && evidence.Subject == acceptance.SignerSubjectID &&
		evidence.PartyType == model.MerchantAgreementPartyType && evidence.PartyID == agreement.MerchantProfileID.UUID() &&
		evidence.AgreementID == agreement.ID && evidence.TemplateVersion == agreement.TemplateVersion &&
		evidence.DocumentSHA256 == agreement.DocumentSHA256 && evidence.AuthorityID == acceptance.SigningAuthorityID &&
		isPointEvidenceDigest(evidence.AuthorityEvidenceSHA256) && evidence.AcceptedAt.Equal(acceptance.AcceptedAt) &&
		evidence.CorrelationID != uuid.Nil
}

func isPointEvidenceDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return false
	}

	return len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}
