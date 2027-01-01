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
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPointActivationLegalRefreshOutsideTransactionAndExactRelock(t *testing.T) {
	h, scope, evidence, probe := newPointActivationLegalFixture(t)
	ctx := t.Context()

	proof, err := h.uc.RefreshPointActivationLegal(ctx, scope, evidence)
	require.NoError(t, err)
	require.EqualValues(t, 12, proof.MerchantVersion())
	require.Equal(t, probe.party.Counterparty.MerchantLegal.SubjectID, proof.ContractingSubject())

	err = h.uc.RequireCurrentPointActivationLegal(ctx, fakeTx{}, scope, evidence, proof)
	require.NoError(t, err)
	require.Equal(t, 1, probe.refreshCalls)
	require.Equal(t, 1, probe.fenceCalls)

	revised := evidence
	revised.ApprovalRevision++
	err = h.uc.RequireCurrentPointActivationLegal(ctx, fakeTx{}, scope, revised, proof)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	rotated := evidence
	rotated.Master.DocumentSHA256 = strings.Repeat("c", 64)
	err = h.uc.RequireCurrentPointActivationLegal(ctx, fakeTx{}, scope, rotated, proof)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	otherPoint := scope
	otherPoint.AcceptancePointID = model.MerchantAcceptancePointID{9}
	err = h.uc.RequireCurrentPointActivationLegal(ctx, fakeTx{}, otherPoint, evidence, proof)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, 1, probe.fenceCalls, "a different approval, document or point must not consume the proof")

	// Reject changed frozen parties even if both rows were replaced together
	// with a matching snapshot and the document IDs still look identical.
	changePointActivationParty(t, h, evidence.Master.ID, func(p *model.AgreementPartySnapshot) {
		p.Counterparty.MerchantLegal.LegalDataVersion = "another-revision"
	})
	changePointActivationParty(t, h, evidence.Annex.ID, func(p *model.AgreementPartySnapshot) {
		p.Counterparty.MerchantLegal.LegalDataVersion = "another-revision"
	})

	err = h.uc.RequireCurrentPointActivationLegal(ctx, fakeTx{}, scope, evidence, proof)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, 1, probe.fenceCalls)
}

func TestActivePointLegalRefreshUsesExactPublicationLifecycle(t *testing.T) {
	h, scope, pending, probe := newPointActivationLegalFixture(t)
	ctx := t.Context()
	active := PointLinkPublicationEvidence{Local: pending}
	active.Local.Point.Status = model.ActiveAcceptancePointStatus
	active.Local.Point.LifecycleRevision = 3
	active.Activation.MerchantReferenceVersion = 11

	proof, err := h.uc.RefreshActivePointLegal(ctx, scope, active)
	require.NoError(t, err)
	require.EqualValues(t, 12, proof.MerchantVersion())
	require.Equal(t, 1, probe.refreshCalls)
	require.NoError(t, h.uc.RequireCurrentActivePointLegal(ctx, fakeTx{}, scope, active, proof))

	_, err = h.uc.RefreshPointActivationLegal(ctx, scope, active.Local)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	pending.Point.LifecycleRevision = active.Local.Point.LifecycleRevision
	err = h.uc.RequireCurrentPointActivationLegal(ctx, fakeTx{}, scope, pending, proof)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	resumed := active
	resumed.Local.Point.LifecycleRevision++
	err = h.uc.RequireCurrentActivePointLegal(ctx, fakeTx{}, scope, resumed, proof)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	suspended := active
	suspended.Local.Point.Status = model.SuspendedAcceptancePointStatus
	_, err = h.uc.RefreshActivePointLegal(ctx, scope, suspended)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, 1, probe.refreshCalls, "wrong local states must be rejected before provider use")
	require.Equal(t, 1, probe.fenceCalls, "another lifecycle cannot reuse the proof")

	oldRevision := active
	oldRevision.Activation.MerchantReferenceVersion = 13
	_, err = h.uc.RefreshActivePointLegal(ctx, scope, oldRevision)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	probe.refreshErr = cerr.ServiceUnavailable(errors.New("legal reference intentionally unavailable"))
	proof, err = h.uc.RefreshActivePointLegal(ctx, scope, active)
	require.ErrorIs(t, err, probe.refreshErr)
	require.Zero(t, proof.MerchantVersion())
}

func TestActivePointLegalPlansShareOnlyIdenticalPartiesAndKeepExactProofs(t *testing.T) {
	h, scope, pending, probe := newPointActivationLegalFixture(t)
	ctx := t.Context()
	first := PointLinkPublicationEvidence{Local: pending}
	first.Local.Point.Status = model.ActiveAcceptancePointStatus
	first.Local.Point.LifecycleRevision = 3
	first.Activation.MerchantReferenceVersion = 11

	second := first
	second.Local.PlanVersionID = model.FinancingPlanVersionID{2}
	second.Local.Annex.ID = model.AgreementID{8}
	second.Local.Legal.AnnexConsentCommandID = uuid.New()
	secondAnnex := h.agreements.agreements[first.Local.Annex.ID]
	secondAnnex.ID = second.Local.Annex.ID
	h.agreements.agreements[secondAnnex.ID] = secondAnnex

	invalid := second
	invalid.Local.Annex.ID = model.AgreementID{9}
	invalidAnnex := secondAnnex
	invalidAnnex.ID = invalid.Local.Annex.ID
	h.agreements.agreements[invalidAnnex.ID] = invalidAnnex
	changePointActivationParty(t, h, invalidAnnex.ID, func(p *model.AgreementPartySnapshot) {
		p.Counterparty.MerchantLegal.LegalDataVersion = "changed"
	})

	results, err := h.uc.RefreshActivePointLegalPlans(ctx, scope, []PointLinkPublicationEvidence{first, invalid, second})
	require.NoError(t, err)
	require.Len(t, results, 3)
	require.NoError(t, results[0].Err)
	require.True(t, cerr.IsCode(results[1].Err, cerr.CodeConflict))
	require.NoError(t, results[2].Err)
	require.Equal(t, 1, probe.refreshCalls, "only identical frozen parties share the provider read")
	require.NoError(t, h.uc.RequireCurrentActivePointLegal(ctx, fakeTx{}, scope, first, results[0].Proof))
	require.NoError(t, h.uc.RequireCurrentActivePointLegal(ctx, fakeTx{}, scope, second, results[2].Proof))
	require.True(t, cerr.IsCode(h.uc.RequireCurrentActivePointLegal(ctx, fakeTx{}, scope, second, results[0].Proof), cerr.CodeConflict), "same party must not permit proof replay for another Annex")
	require.Equal(t, 2, probe.fenceCalls)
	batch, err := h.uc.RequireCurrentActivePointLegalPlans(ctx, fakeTx{}, scope, []PointActiveLegalPlanCheck{
		{Evidence: first, Proof: results[0].Proof},
		{Evidence: second, Proof: results[0].Proof},
		{Evidence: second, Proof: results[2].Proof},
	})
	require.NoError(t, err)
	require.Len(t, batch, 3)
	require.NoError(t, batch[0])
	require.True(t, cerr.IsCode(batch[1], cerr.CodeConflict))
	require.NoError(t, batch[2])
	require.Equal(t, 3, probe.fenceCalls, "identical authoritative parties and revisions share only the final reference floor check")
}

func TestPointActivationLegalDeniesMixedMissingAndStaleAuthority(t *testing.T) {
	t.Run("documents do not freeze the same party", func(t *testing.T) {
		h, scope, evidence, probe := newPointActivationLegalFixture(t)
		changePointActivationParty(t, h, evidence.Annex.ID, func(p *model.AgreementPartySnapshot) {
			p.Counterparty.MerchantLegal.SubjectID = model.ExternalSubjectID{9}
		})

		_, err := h.uc.RefreshPointActivationLegal(t.Context(), scope, evidence)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
		require.Zero(t, probe.refreshCalls)
	})

	t.Run("provider unavailable", func(t *testing.T) {
		h, scope, evidence, probe := newPointActivationLegalFixture(t)
		probe.refreshErr = cerr.ServiceUnavailable(errors.New("legal reference intentionally unavailable"))

		proof, err := h.uc.RefreshPointActivationLegal(t.Context(), scope, evidence)
		require.ErrorIs(t, err, probe.refreshErr)
		require.Zero(t, proof.MerchantVersion())
		require.True(t, proof.ContractingSubject().IsZero())
	})

	t.Run("older or absent merchant observation", func(t *testing.T) {
		h, scope, evidence, probe := newPointActivationLegalFixture(t)
		probe.version = 0

		_, err := h.uc.RefreshPointActivationLegal(t.Context(), scope, evidence)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	})

	t.Run("legal validity ends between refresh and write", func(t *testing.T) {
		h, scope, evidence, probe := newPointActivationLegalFixture(t)
		until := h.now.Add(time.Second)
		for _, id := range []model.AgreementID{evidence.Master.ID, evidence.Annex.ID} {
			changePointActivationParty(t, h, id, func(p *model.AgreementPartySnapshot) {
				p.Counterparty.MerchantLegal.ValidUntil = &until
			})
		}

		proof, err := h.uc.RefreshPointActivationLegal(t.Context(), scope, evidence)
		require.NoError(t, err)
		h.uc.clock = adapterclock.NewFixed(until, time.UTC)

		err = h.uc.RequireCurrentPointActivationLegal(t.Context(), fakeTx{}, scope, evidence, proof)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
		require.Zero(t, probe.fenceCalls)
	})

	t.Run("official reference floor advanced", func(t *testing.T) {
		h, scope, evidence, probe := newPointActivationLegalFixture(t)
		probe.fenceErr = cerr.Conflict(errors.New("reference floor advanced"))
		proof, err := h.uc.RefreshPointActivationLegal(t.Context(), scope, evidence)
		require.NoError(t, err)

		err = h.uc.RequireCurrentPointActivationLegal(t.Context(), fakeTx{}, scope, evidence, proof)
		require.ErrorIs(t, err, probe.fenceErr)
		require.Equal(t, 1, probe.fenceCalls)
	})
}

func newPointActivationLegalFixture(t *testing.T) (*harness, model.MerchantPointPaymentLinkScope, PointActivationEvidence, *pointActivationLegalSourceProbe) {
	t.Helper()

	h, offer := pointCheckoutLegalFixture(t)
	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: offer.Source.MerchantProfileID, AcceptancePointID: offer.Source.AcceptancePointID,
		ExternalMerchantID: fixtureExternalMerchant,
	}
	evidence := PointActivationEvidence{
		Point: model.MerchantAcceptancePoint{
			ID: scope.AcceptancePointID, MerchantProfileID: scope.MerchantProfileID,
			Status:       model.PendingReadinessAcceptancePointStatus,
			SalesChannel: model.SalesChannelSnapshot{ExternalMerchantID: scope.ExternalMerchantID},
		},
		Master: offer.Master, Annex: offer.Annex, PlanVersionID: model.FinancingPlanVersionID{1}, ApprovalRevision: 1,
		Legal: PointCheckoutLegalEvidence{
			MasterConsentCommandID: h.agreements.masterConsents[0].CommandID,
			AnnexConsentCommandID:  h.agreements.masterConsents[1].CommandID,
		},
	}
	pool := &pointActivationLegalPoolProbe{}
	probe := &pointActivationLegalSourceProbe{test: t, pool: pool, scope: scope, version: 12}
	h.uc.pool = pool
	h.uc.generationSource = probe
	return h, scope, evidence, probe
}

func changePointActivationParty(t *testing.T, h *harness, id model.AgreementID, change func(*model.AgreementPartySnapshot)) {
	t.Helper()

	agreement := h.agreements.agreements[id]
	var party model.AgreementPartySnapshot
	require.NoError(t, json.Unmarshal(agreement.PartySnapshot, &party))
	change(&party)
	raw, err := json.Marshal(party)
	require.NoError(t, err)
	agreement.PartySnapshot = raw
	h.agreements.agreements[id] = agreement
}

type pointActivationLegalPoolProbe struct {
	repo.Pool
	leased bool
}

func (p *pointActivationLegalPoolProbe) Conn(ctx context.Context, handler repo.ConnHandler) error {
	p.leased = true
	defer func() { p.leased = false }()

	return handler(ctx, fakeConn{})
}

type pointActivationLegalSourceProbe struct {
	GenerationSource
	test         *testing.T
	pool         *pointActivationLegalPoolProbe
	scope        model.MerchantPointPaymentLinkScope
	party        model.AgreementPartySnapshot
	version      int64
	refreshErr   error
	fenceErr     error
	refreshCalls int
	fenceCalls   int
}

func (p *pointActivationLegalSourceProbe) RevalidateMerchantLegalEvidence(
	_ context.Context, input GenerateInput, party model.AgreementPartySnapshot,
) (int64, error) {
	p.refreshCalls++
	p.party = party
	require.False(p.test, p.pool.leased, "the provider must run after releasing the read connection")
	require.Equal(p.test, model.AcceptancePointCommercialAnnexAgreementType, input.AgreementType)
	require.Equal(p.test, &p.scope.MerchantProfileID, input.MerchantProfileID)
	require.Equal(p.test, p.scope.ExternalMerchantID, party.Counterparty.MerchantLegal.MerchantID)
	return p.version, p.refreshErr
}

func (p *pointActivationLegalSourceProbe) RequireCurrentMerchantIssuance(
	_ context.Context,
	tx repo.Tx,
	profile model.MerchantProfileID,
	party model.AgreementPartySnapshot,
	version int64,
) error {
	p.fenceCalls++
	require.NotNil(p.test, tx)
	require.Equal(p.test, p.scope.MerchantProfileID, profile)
	require.Equal(p.test, p.party, party)
	require.Equal(p.test, p.version, version)
	return p.fenceErr
}
