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

func TestLockPointCheckoutLegalEvidenceRequiresBothExactConsents(t *testing.T) {
	h, offer := pointCheckoutLegalFixture(t)
	probe := &pointLegalAgreementProbe{Agreement: h.agreements}
	h.uc.agreements = probe

	evidence, err := h.uc.LockPointCheckoutLegalEvidence(context.Background(), fakeTx{}, offer)
	require.NoError(t, err)
	require.Equal(t, h.agreements.masterConsents[0].CommandID, evidence.MasterConsentCommandID)
	require.Equal(t, h.agreements.masterConsents[1].CommandID, evidence.AnnexConsentCommandID)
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
		"annex consent missing": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents = h.agreements.masterConsents[:1]
		},
		"master consent missing": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents = h.agreements.masterConsents[1:]
		},
		"receipt for mismatched digest": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].Agreement.DocumentSHA256 = strings.Repeat("c", 64)
		},
		"receipt for different template revision": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].Agreement.TemplateVersion++
		},
		"receipt cannot follow activation": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].AcknowledgedAt = h.now
		},
		"missing authentication context": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].Context = model.ContextID{}
		},
		"receipt points to another signer": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].Actor = model.SubjectID{9}
		},
		"receipt for different master": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].MasterAgreementID = model.AgreementID{9}
		},
		"same command is not independent consent": func(h *harness, _ *model.PointCheckoutOfferFreeze) {
			h.agreements.masterConsents[1].CommandID = h.agreements.masterConsents[0].CommandID
		},
		"unexpected signature count": func(h *harness, offer *model.PointCheckoutOfferFreeze) {
			annex := h.agreements.agreements[offer.Annex.ID]
			annex.RequiredAcceptanceCount = 2
			h.agreements.agreements[offer.Annex.ID] = annex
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

func (q pointLegalAgreementProbeTx) GetMerchantOnboardingConsent(ctx context.Context, id model.AgreementID) (model.MerchantOnboardingConsent, error) {
	q.probe.receiptReads = append(q.probe.receiptReads, id)
	if q.probe.receiptErr != nil {
		return model.MerchantOnboardingConsent{}, q.probe.receiptErr
	}

	return q.AgreementTxQueryer.GetMerchantOnboardingConsent(ctx, id)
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
	parties, err := (&masterFixtureSource{}).ResolveParties(context.Background(), GenerateInput{})
	require.NoError(t, err)
	parties.Counterparty.MerchantLegal.VerifiedAt = start
	raw, err := json.Marshal(parties)
	require.NoError(t, err)
	signer := model.SubjectID(parties.Counterparty.MerchantLegal.SubjectID.UUID())
	for i, agreement := range []model.Agreement{master, annex} {
		agreement.PartySnapshot = raw
		h.agreements.agreements[agreement.ID] = agreement
		consent := model.MerchantOnboardingConsent{
			CommandID: uuid.New(), MerchantProfileID: owner, Actor: signer,
			Agreement: model.PointOfferAgreementFreeze{
				ID: agreement.ID, TemplateID: agreement.TemplateID,
				TemplateVersion: agreement.TemplateVersion, DocumentSHA256: agreement.DocumentSHA256,
			},
			Tenant: model.TenantID{1}, Context: model.ContextID{1}, AcknowledgedAt: governing,
		}
		if i == 1 {
			consent.AcceptancePointID, consent.MasterAgreementID = point, master.ID
		}

		h.agreements.masterConsents = append(h.agreements.masterConsents, consent)
	}

	return h, offer
}
