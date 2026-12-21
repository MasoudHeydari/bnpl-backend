package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointActivationLegalObservation is opaque, command-local proof that Merchant
// confirmed the frozen contracting party for the exact point and documents.
// It must be checked against newly locked evidence before activating the point.
type PointActivationLegalObservation struct {
	fence           pointActivationLegalFence
	party           model.AgreementPartySnapshot
	merchantVersion int64
	observedAt      time.Time
}

// MerchantVersion is the freshly observed official Merchant aggregate version.
func (p PointActivationLegalObservation) MerchantVersion() int64 { return p.merchantVersion }

// ContractingSubject is the Identity subject bound to the exact legal evidence.
func (p PointActivationLegalObservation) ContractingSubject() model.ExternalSubjectID {
	legal := p.party.Counterparty.MerchantLegal
	if legal == nil {
		return model.ExternalSubjectID{}
	}

	return legal.SubjectID
}

type pointActivationLegalFence struct {
	scope         model.MerchantPointPaymentLinkScope
	master        model.PointOfferAgreementFreeze
	annex         model.PointOfferAgreementFreeze
	consents      PointCheckoutLegalEvidence
	pointRevision int64
	pointStatus   model.MerchantAcceptancePointStatus
	planVersion   model.FinancingPlanVersionID
	approval      int64
}

// RefreshPointActivationLegal reloads exact issued documents in one read-only
// snapshot, releases the database connection, then uses the existing legal
// provider to verify their common frozen party. It does not expose personal
// data, persist a consent, or replace a missing legal reference.
func (uc *UseCase) RefreshPointActivationLegal(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointActivationEvidence,
) (PointActivationLegalObservation, error) {
	return uc.refreshPointLegal(ctx, scope, evidence, model.PendingReadinessAcceptancePointStatus)
}

// RefreshActivePointLegal revalidates the frozen contracting party for a
// live publication or first financial confirmation, never an activation request.
func (uc *UseCase) RefreshActivePointLegal(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointLinkPublicationEvidence,
) (PointActivationLegalObservation, error) {
	proof, err := uc.refreshPointLegal(ctx, scope, evidence.Local, model.ActiveAcceptancePointStatus)
	if err != nil {
		return PointActivationLegalObservation{}, err
	}

	if evidence.Activation.MerchantReferenceVersion <= 0 ||
		proof.MerchantVersion() < evidence.Activation.MerchantReferenceVersion {
		return PointActivationLegalObservation{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return proof, nil
}

func (uc *UseCase) refreshPointLegal(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointActivationEvidence,
	status model.MerchantAcceptancePointStatus,
) (PointActivationLegalObservation, error) {
	const op = "agreementuc.UseCase.refreshPointLegal"

	fence, err := makePointActivationLegalFence(scope, evidence, status)
	if err != nil {
		return PointActivationLegalObservation{}, err
	}

	var party model.AgreementPartySnapshot
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementsQ := uc.agreements.Tx(tx)
			var readErr error
			party, readErr = loadPointActivationParty(ctx, agreementsQ, fence, uc.clock.Now().UTC())
			return readErr
		})
	})
	if err != nil {
		return PointActivationLegalObservation{}, fmt.Errorf("%s: read immutable agreement parties: %w", op, err)
	}

	// Annex issuance freezes the same exact party as Master. One authoritative
	// refresh verifies both; a changed subject or legal revision fails closed.
	version, err := uc.generationSource.RevalidateMerchantLegalEvidence(ctx, GenerateInput{
		AgreementType:     model.AcceptancePointCommercialAnnexAgreementType,
		MerchantProfileID: &scope.MerchantProfileID,
	}, party)
	if err != nil {
		return PointActivationLegalObservation{}, fmt.Errorf("%s: refresh authoritative Merchant legal evidence: %w", op, err)
	}

	at := uc.clock.Now().UTC()
	if version <= 0 || version < party.Counterparty.MerchantVersion || !currentPointActivationParty(party, scope.ExternalMerchantID, at) {
		return PointActivationLegalObservation{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return PointActivationLegalObservation{fence: fence, party: party, merchantVersion: version, observedAt: at}, nil
}

// RequireCurrentPointActivationLegal verifies command-local proof against the
// evidence currently held by LockPointActivationEvidence. It uses no remote
// I/O and does not permit a proof bound to a different point or approval.
func (uc *UseCase) RequireCurrentPointActivationLegal(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointActivationEvidence,
	proof PointActivationLegalObservation,
) error {
	return uc.requireCurrentPointLegal(
		ctx,
		tx,
		scope,
		evidence,
		proof,
		model.PendingReadinessAcceptancePointStatus,
	)
}

// RequireCurrentActivePointLegal checks the active point's command-local proof
// while the caller still holds the point and governing agreement fences.
func (uc *UseCase) RequireCurrentActivePointLegal(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointLinkPublicationEvidence,
	proof PointActivationLegalObservation,
) error {
	if evidence.Activation.MerchantReferenceVersion <= 0 ||
		proof.MerchantVersion() < evidence.Activation.MerchantReferenceVersion {
		return cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return uc.requireCurrentPointLegal(
		ctx,
		tx,
		scope,
		evidence.Local,
		proof,
		model.ActiveAcceptancePointStatus,
	)
}

func (uc *UseCase) requireCurrentPointLegal(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	evidence PointActivationEvidence,
	proof PointActivationLegalObservation,
	status model.MerchantAcceptancePointStatus,
) error {
	const op = "agreementuc.UseCase.requireCurrentPointLegal"

	if tx == nil {
		return cerr.InternalError(fmt.Errorf("%s: activation transaction is required", op))
	}

	fence, err := makePointActivationLegalFence(scope, evidence, status)
	if err != nil {
		return err
	}

	at := uc.clock.Now().UTC()
	if proof.fence != fence || proof.observedAt.IsZero() || proof.observedAt.After(at) ||
		proof.merchantVersion <= 0 || proof.merchantVersion < proof.party.Counterparty.MerchantVersion ||
		!currentPointActivationParty(proof.party, scope.ExternalMerchantID, at) {
		return cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	agreementsQ := uc.agreements.Tx(tx)
	party, err := loadPointActivationParty(ctx, agreementsQ, fence, at)
	if err != nil {
		return fmt.Errorf("%s: reread locked agreement parties: %w", op, err)
	}

	if !reflect.DeepEqual(party, proof.party) {
		return cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	// The source checks the current aggregate/contracting subject and official
	// reference revision fence under the same activation transaction.
	err = uc.generationSource.RequireCurrentMerchantIssuance(ctx, tx, scope.MerchantProfileID, proof.party, proof.merchantVersion)
	if err != nil {
		return fmt.Errorf("%s: fence authoritative legal evidence: %w", op, err)
	}

	return nil
}

func makePointActivationLegalFence(
	scope model.MerchantPointPaymentLinkScope,
	evidence PointActivationEvidence,
	status model.MerchantAcceptancePointStatus,
) (pointActivationLegalFence, error) {
	point := evidence.Point
	if scope.MerchantProfileID.IsZero() || scope.ExternalMerchantID.IsZero() || scope.AcceptancePointID.IsZero() ||
		point.ID != scope.AcceptancePointID || point.MerchantProfileID != scope.MerchantProfileID ||
		point.SalesChannel.ExternalMerchantID != scope.ExternalMerchantID ||
		point.Status != status || (status == model.ActiveAcceptancePointStatus && point.LifecycleRevision <= 0) ||
		evidence.Master.ID.IsZero() || evidence.Annex.ID.IsZero() || evidence.Master.ID == evidence.Annex.ID ||
		evidence.Legal.MasterConsentCommandID == uuid.Nil || evidence.Legal.AnnexConsentCommandID == uuid.Nil ||
		evidence.Legal.MasterConsentCommandID == evidence.Legal.AnnexConsentCommandID ||
		evidence.PlanVersionID.IsZero() || evidence.ApprovalRevision <= 0 {
		return pointActivationLegalFence{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return pointActivationLegalFence{
		scope: scope, master: evidence.Master, annex: evidence.Annex, consents: evidence.Legal,
		pointRevision: point.LifecycleRevision, pointStatus: point.Status, planVersion: evidence.PlanVersionID, approval: evidence.ApprovalRevision,
	}, nil
}

func loadPointActivationParty(
	ctx context.Context,
	agreements repo.AgreementQueryer,
	fence pointActivationLegalFence,
	at time.Time,
) (model.AgreementPartySnapshot, error) {
	const op = "agreementuc.loadPointActivationParty"

	master, err := agreements.GetByID(ctx, fence.master.ID)
	if err != nil {
		return model.AgreementPartySnapshot{}, activationLegalReadError(op, "load master", err)
	}

	if !matchesPointLegalDocument(master, fence.master, fence.scope.MerchantProfileID, model.MerchantMasterAgreementType) ||
		master.AcceptancePointID != nil || master.MasterAgreementID != nil || !master.IsEffectiveAt(at) {
		return model.AgreementPartySnapshot{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	annex, err := agreements.GetByID(ctx, fence.annex.ID)
	if err != nil {
		return model.AgreementPartySnapshot{}, activationLegalReadError(op, "load annex", err)
	}

	if !matchesPointLegalDocument(annex, fence.annex, fence.scope.MerchantProfileID, model.AcceptancePointCommercialAnnexAgreementType) ||
		annex.AcceptancePointID == nil || *annex.AcceptancePointID != fence.scope.AcceptancePointID ||
		annex.MasterAgreementID == nil || *annex.MasterAgreementID != master.ID || !annex.IsEffectiveAt(at) {
		return model.AgreementPartySnapshot{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	var masterParty, annexParty model.AgreementPartySnapshot
	if json.Unmarshal(master.PartySnapshot, &masterParty) != nil ||
		json.Unmarshal(annex.PartySnapshot, &annexParty) != nil ||
		!reflect.DeepEqual(masterParty, annexParty) ||
		!currentPointActivationParty(masterParty, fence.scope.ExternalMerchantID, at) {
		return model.AgreementPartySnapshot{}, cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return masterParty, nil
}

func activationLegalReadError(op, step string, err error) error {
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
	}

	return fmt.Errorf("%s: %s: %w", op, step, err)
}

func currentPointActivationParty(party model.AgreementPartySnapshot, owner model.ExternalMerchantID, at time.Time) bool {
	legal := party.Counterparty.MerchantLegal
	return !at.IsZero() && party.Validate() == nil && legal != nil && legal.Kind == "individual" &&
		legal.MerchantID == owner && !legal.VerifiedAt.After(at) &&
		(legal.ValidUntil == nil || at.Before(*legal.ValidUntil))
}
