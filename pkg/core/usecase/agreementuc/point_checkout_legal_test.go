package agreementuc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestLockPointCheckoutLegalEvidenceRequiresBothExactAcceptances(t *testing.T) {
	h, offer := pointCheckoutLegalFixture(t)
	probe := &pointLegalAgreementProbe{Agreement: h.agreements}
	h.uc.agreements = probe

	evidence, err := h.uc.LockPointCheckoutLegalEvidence(context.Background(), fakeTx{}, offer)
	require.NoError(t, err)
	require.Equal(t, []model.AgreementAcceptanceID{{1}}, evidence.MasterAcceptanceIDs)
	require.Equal(t, []model.AgreementAcceptanceID{{2}}, evidence.AnnexAcceptanceIDs)
	require.Equal(t, []model.AgreementID{offer.Master.ID, offer.Annex.ID}, probe.locks)
	require.Equal(t, []model.AgreementID{offer.Master.ID, offer.Annex.ID}, probe.receiptReads)
}

func TestLockPointCheckoutLegalEvidenceDeniesInvalidOrStaleEvidence(t *testing.T) {
	for name, change := range map[string]func(*harness, *model.PointCheckoutOfferFreeze){
		"missing checkout generation": func(_ *harness, offer *model.PointCheckoutOfferFreeze) {
			offer.Source.EvaluationGeneration = 0
		},
		"wrong merchant": func(_ *harness, offer *model.PointCheckoutOfferFreeze) {
			offer.Source.MerchantProfileID = model.MerchantProfileID{9}
		},
		"wrong point": func(_ *harness, offer *model.PointCheckoutOfferFreeze) {
			offer.Source.AcceptancePointID = model.MerchantAcceptancePointID{9}
		},
		"missing master": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			delete(h.agreements.agreements, offer.Master.ID)
		},
		"legacy master": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			master := h.agreements.agreements[offer.Master.ID]
			master.AgreementType = model.MerchantCooperationAgreementType
			h.agreements.agreements[offer.Master.ID] = master
		},
		"annex binds another master": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			annex := h.agreements.agreements[offer.Annex.ID]
			other := model.AgreementID{9}
			annex.MasterAgreementID = &other
			h.agreements.agreements[offer.Annex.ID] = annex
		},
		"annex expired at exclusive boundary": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			annex := h.agreements.agreements[offer.Annex.ID]
			annex.ValidTo = &h.now
			h.agreements.agreements[offer.Annex.ID] = annex
		},
		"master superseded": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			master := h.agreements.agreements[offer.Master.ID]
			master.SupersededAt = &h.now
			h.agreements.agreements[offer.Master.ID] = master
		},
		"draft annex": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			annex := h.agreements.agreements[offer.Annex.ID]
			annex.Status = model.DraftAgreementStatus
			annex.GoverningSince = nil
			h.agreements.agreements[offer.Annex.ID] = annex
		},
		"substituted master PDF": func(_ *harness, offer *model.PointCheckoutOfferFreeze) {
			offer.Master.DocumentSHA256 = strings.Repeat("c", 64)
		},
		"substituted annex template revision": func(_ *harness, offer *model.PointCheckoutOfferFreeze) {
			offer.Annex.TemplateVersion++
		},
		"annex acceptance missing": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances = h.agreements.acceptances[:1]
		},
		"master acceptance missing": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances = h.agreements.acceptances[1:]
		},
		"receipt for mismatched digest": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances[1].DocumentSHA256 = strings.Repeat("c", 64)
		},
		"receipt for different template revision": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances[1].TemplateVersion++
		},
		"receipt cannot follow activation": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances[1].AcceptedAt = h.now
		},
		"blank signed evidence": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances[1].Evidence = nil
		},
		"receipt points to another signer": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances[1].SignerSubjectID = model.SubjectID{9}
		},
		"receipt changed authority": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.acceptances[1].SigningAuthorityID = model.SigningAuthorityID{9}
		},
		"insufficient distinct signers": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			annex := h.agreements.agreements[offer.Annex.ID]
			annex.RequiredAcceptanceCount = 2
			h.agreements.agreements[offer.Annex.ID] = annex
			duplicate := h.agreements.acceptances[1]
			duplicate.ID = model.AgreementAcceptanceID{3}
			h.agreements.acceptances = append(h.agreements.acceptances, duplicate)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, offer := pointCheckoutLegalFixture(t)
			change(h, &offer)

			evidence, err := h.uc.LockPointCheckoutLegalEvidence(context.Background(), fakeTx{}, offer)
			require.ErrorIs(t, err, ErrPointCheckoutLegalEvidenceRequired)
			require.Empty(t, evidence)
		})
	}
}

func TestLockPointCheckoutLegalEvidenceChecksExpiryAfterAnnexLock(t *testing.T) {
	h, offer := pointCheckoutLegalFixture(t)
	expires := h.now.Add(time.Second)
	annex := h.agreements.agreements[offer.Annex.ID]
	annex.ValidTo = &expires
	h.agreements.agreements[offer.Annex.ID] = annex
	probe := &pointLegalAgreementProbe{
		Agreement: h.agreements,
		afterLock: func(id model.AgreementID) {
			if id == offer.Annex.ID {
				h.uc.clock = adapterclock.NewFixed(expires, time.UTC)
			}
		},
	}
	h.uc.agreements = probe

	evidence, err := h.uc.LockPointCheckoutLegalEvidence(context.Background(), fakeTx{}, offer)
	require.ErrorIs(t, err, ErrPointCheckoutLegalEvidenceRequired)
	require.Empty(t, evidence)
	require.Empty(t, probe.receiptReads)
}

func TestLockPointCheckoutLegalEvidenceDistinguishesReadFailureFromDenial(t *testing.T) {
	h, offer := pointCheckoutLegalFixture(t)
	unavailable := errors.New("test repository read failure")
	h.uc.agreements = &pointLegalAgreementProbe{Agreement: h.agreements, receiptErr: unavailable}

	evidence, err := h.uc.LockPointCheckoutLegalEvidence(context.Background(), fakeTx{}, offer)
	require.ErrorIs(t, err, unavailable)
	require.NotErrorIs(t, err, ErrPointCheckoutLegalEvidenceRequired)
	require.Empty(t, evidence)
}

type pointLegalAgreementProbe struct {
	repo.Agreement
	locks        []model.AgreementID
	receiptReads []model.AgreementID
	receiptErr   error
	afterLock    func(model.AgreementID)
}

func (p *pointLegalAgreementProbe) Tx(tx repo.Tx) repo.AgreementTxQueryer {
	return pointLegalAgreementProbeTx{AgreementTxQueryer: p.Agreement.Tx(tx), probe: p}
}

type pointLegalAgreementProbeTx struct {
	repo.AgreementTxQueryer
	probe *pointLegalAgreementProbe
}

func (q pointLegalAgreementProbeTx) LockByID(ctx context.Context, id model.AgreementID) (model.Agreement, error) {
	q.probe.locks = append(q.probe.locks, id)
	if q.probe.afterLock != nil {
		q.probe.afterLock(id)
	}

	return q.AgreementTxQueryer.LockByID(ctx, id)
}

func (q pointLegalAgreementProbeTx) ListAcceptances(ctx context.Context, id model.AgreementID) ([]model.AgreementAcceptance, error) {
	q.probe.receiptReads = append(q.probe.receiptReads, id)
	if q.probe.receiptErr != nil {
		return nil, q.probe.receiptErr
	}

	return q.AgreementTxQueryer.ListAcceptances(ctx, id)
}

func pointCheckoutLegalFixture(t *testing.T) (*harness, model.PointCheckoutOfferFreeze) {
	t.Helper()

	h := newHarness(t)
	owner := model.MerchantProfileID{1}
	point := model.MerchantAcceptancePointID{1}
	start := h.now.Add(-time.Hour)
	governing := h.now.Add(-time.Minute)
	master := model.Agreement{
		ID: model.AgreementID{1}, AgreementType: model.MerchantMasterAgreementType,
		PartyType: model.MerchantAgreementPartyType, MerchantProfileID: &owner, Status: model.ActiveAgreementStatus,
		TemplateID: model.AgreementTemplateID{1}, TemplateVersion: 1, RequiredAcceptanceCount: 1,
		CreatedAt: start, GoverningSince: &governing,
		DocumentSHA256: strings.Repeat("a", 64), DocumentContentType: pdfContentType, DocumentStorageKey: "test-master",
	}
	annex := master
	annex.ID = model.AgreementID{2}
	annex.AgreementType = model.AcceptancePointCommercialAnnexAgreementType
	annex.TemplateID = model.AgreementTemplateID{2}
	annex.DocumentSHA256 = strings.Repeat("b", 64)
	annex.DocumentStorageKey = "test-annex"
	annex.MasterAgreementID = &master.ID
	annex.AcceptancePointID = &point
	offer := model.PointCheckoutOfferFreeze{
		Source: model.PointCheckoutSource{
			SessionID: model.CheckoutSessionID{1}, CustomerID: model.CustomerID{1},
			EvaluationGeneration: 1, MerchantProfileID: owner, AcceptancePointID: point, PaymentLinkVersionID: model.MerchantPaymentLinkID{1},
		},
		Master: model.PointOfferAgreementFreeze{
			ID: master.ID, TemplateID: master.TemplateID, TemplateVersion: master.TemplateVersion, DocumentSHA256: master.DocumentSHA256,
		},
		Annex: model.PointOfferAgreementFreeze{
			ID: annex.ID, TemplateID: annex.TemplateID, TemplateVersion: annex.TemplateVersion, DocumentSHA256: annex.DocumentSHA256,
		},
	}
	signer := model.SubjectID{1}
	authorityID := model.SigningAuthorityID{1}
	for i, agreement := range []model.Agreement{master, annex} {
		h.agreements.agreements[agreement.ID] = agreement

		evidence, err := json.Marshal(acceptanceEvidence{
			Version: 1, AuthSource: acceptanceAuthSourceTrustedGateway, Actor: signer, Subject: signer,
			PartyType: agreement.PartyType, PartyID: owner.UUID(), AgreementID: agreement.ID,
			TemplateVersion: agreement.TemplateVersion, DocumentSHA256: agreement.DocumentSHA256,
			AuthorityID: authorityID, AuthorityEvidenceSHA256: strings.Repeat("c", 64),
			AcceptedAt: governing, CorrelationID: uuid.New(),
		})
		require.NoError(t, err)

		h.agreements.acceptances = append(h.agreements.acceptances, model.AgreementAcceptance{
			ID: model.AgreementAcceptanceID{byte(i + 1)}, AgreementID: agreement.ID, SignerSubjectID: signer,
			SigningAuthorityID: authorityID, DocumentSHA256: agreement.DocumentSHA256, TemplateVersion: agreement.TemplateVersion,
			AcceptedAt: governing, Evidence: evidence,
		})
	}

	return h, offer
}
