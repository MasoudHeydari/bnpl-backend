package agreementuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestNewRejectsMissingDependenciesAndProductionNoop(t *testing.T) {
	h := newHarness(t)

	_, err := New(
		nil,
		h.agreements,
		&fakeGuaranteeAccounts{},
		h.authorities,
		h.decisions,
		h.store,
		h.renderer,
		nil,
		nil,
		nil,
		"",
		h.uc.merchantProfiles,
		h.uc.commandReceipts,
		h.uc.generationSource,
		h.uc.merchantReference,
		h.uc.merchantVersions,
	)
	require.Error(t, err)

	disabled := newMemoryStore()
	disabled.disabled = true

	_, err = New(
		fakePool{},
		h.agreements,
		&fakeGuaranteeAccounts{},
		h.authorities,
		h.decisions,
		disabled,
		h.renderer,
		h.uc.idGenerator,
		h.uc.fingerprintHasher,
		h.uc.clock,
		model.ProductionRuntimeEnvironment,
		h.uc.merchantProfiles,
		h.uc.commandReceipts,
		h.uc.generationSource,
		h.uc.merchantReference,
		h.uc.merchantVersions,
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "disabled object store")

	_, err = New(
		fakePool{},
		h.agreements,
		&fakeGuaranteeAccounts{},
		h.authorities,
		h.decisions,
		disabled,
		h.renderer,
		h.uc.idGenerator,
		h.uc.fingerprintHasher,
		h.uc.clock,
		model.DevelopmentRuntimeEnvironment,
		h.uc.merchantProfiles,
		h.uc.commandReceipts,
		h.uc.generationSource,
		h.uc.merchantReference,
		h.uc.merchantVersions,
	)
	require.NoError(t, err)
	_, err = New(
		fakePool{},
		h.agreements,
		&fakeGuaranteeAccounts{},
		h.authorities,
		h.decisions,
		h.store,
		h.renderer,
		h.uc.idGenerator,
		h.uc.fingerprintHasher,
		h.uc.clock,
		model.DevelopmentRuntimeEnvironment,
		h.uc.merchantProfiles,
		nil,
		h.uc.generationSource,
		h.uc.merchantReference,
		h.uc.merchantVersions,
	)
	require.ErrorContains(t, err, "command receipts")

}

func TestTemplateLifecycle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	template, err := h.uc.CreateTemplate(ctx, CreateTemplateInput{CommandID: uuid.New(),
		Code:          "merchant_coop",
		AgreementType: model.MerchantCooperationAgreementType,
		Name:          "Cooperation",
		Actor:         h.admin,
	})
	require.NoError(t, err)
	require.Equal(t, model.DraftAgreementTemplateStatus, template.Status)

	_, err = h.uc.CreateTemplate(ctx, CreateTemplateInput{CommandID: uuid.New(),
		Code:          "merchant_coop",
		AgreementType: model.MerchantCooperationAgreementType,
		Name:          "Duplicate",
		Actor:         h.admin,
	})
	requireCode(t, err, cerr.CodeConflict)

	_, err = h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(), TemplateID: template.ID, HTMLBody: "{{", Actor: h.admin})
	requireCode(t, err, cerr.CodeInvalidArgument)

	version, err := h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		TemplateID: template.ID,
		HTMLBody:   merchantTemplateBody,
		Actor:      h.admin,
	})
	require.NoError(t, err)
	require.Equal(t, 1, version.Version)

	_, err = h.uc.ActivateTemplate(ctx, ActivateTemplateInput{CommandID: uuid.New(), Actor: h.admin, TemplateID: template.ID, Version: 1})
	requireCode(t, err, cerr.CodeConflict)

	published, err := h.uc.PublishVersion(ctx, PublishVersionInput{CommandID: uuid.New(), TemplateID: template.ID, Version: 1, Actor: h.admin})
	require.NoError(t, err)
	require.True(t, published.IsPublished())

	_, err = h.uc.PublishVersion(ctx, PublishVersionInput{CommandID: uuid.New(), TemplateID: template.ID, Version: 1, Actor: h.admin})
	requireCode(t, err, cerr.CodeConflict)

	active, err := h.uc.ActivateTemplate(ctx, ActivateTemplateInput{CommandID: uuid.New(), Actor: h.admin, TemplateID: template.ID, Version: 1})
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementTemplateStatus, active.Status)
	require.Equal(t, 1, active.CurrentVersion)

	list, err := h.uc.ListTemplates(ctx, repo.AgreementTemplateListFilter{Status: model.RetiredAgreementTemplateStatus})
	require.NoError(t, err)
	require.NotNil(t, list)
	require.Empty(t, list)
}

func TestV1AgreementTemplatesCanBeVersionedWithoutEnablingIssuance(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	for _, kind := range []model.AgreementType{model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType} {
		t.Run(string(kind), func(t *testing.T) {
			template, err := h.uc.CreateTemplate(ctx, CreateTemplateInput{
				CommandID: uuid.New(), Code: string(kind), AgreementType: kind, Name: "V1 fixture", Actor: h.admin,
			})
			require.NoError(t, err)
			require.Equal(t, model.DraftAgreementTemplateStatus, template.Status)

			version, err := h.uc.CreateVersion(ctx, CreateVersionInput{
				CommandID: uuid.New(), TemplateID: template.ID, HTMLBody: merchantTemplateBody, Actor: h.admin,
			})
			require.NoError(t, err)

			published, err := h.uc.PublishVersion(ctx, PublishVersionInput{
				CommandID: uuid.New(), TemplateID: template.ID, Version: version.Version, Actor: h.admin,
			})
			require.NoError(t, err)
			require.True(t, published.IsPublished())

			active, err := h.uc.ActivateTemplate(ctx, ActivateTemplateInput{
				CommandID: uuid.New(), TemplateID: template.ID, Version: version.Version, Actor: h.admin,
			})
			require.NoError(t, err)
			require.Equal(t, model.ActiveAgreementTemplateStatus, active.Status)

			profile := model.MerchantProfileID(uuid.New())
			generate := merchantGenerateInput(h, profile, 1)
			generate.AgreementType, generate.TemplateCode = kind, template.Code
			_, err = h.uc.GenerateAgreement(ctx, generate)
			requireCode(t, err, cerr.CodeInvalidArgument)
			require.Empty(t, h.renderer.calls, "template management must not issue a PDF or create an agreement")
		})
	}
}

func TestGenerateAgreementRendersStoresAndIsIdempotent(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	merchantID := model.MerchantProfileID(uuid.New())
	input := merchantGenerateInput(h, merchantID, 1)

	out, err := h.uc.GenerateAgreement(ctx, input)
	require.NoError(t, err)
	require.False(t, out.Replayed)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, out.Agreement.Status)
	require.Nil(t, out.Decision, "document rendering is not a business decision")

	require.Len(t, h.renderer.calls, 1)
	require.Contains(t, h.renderer.calls[0], "فروشگاه نمونه")
	require.Contains(t, h.renderer.calls[0], "250 واحد پایه")

	stored := h.store.objects[h.store.onlyKey(t)]
	digest := sha256.Sum256(stored)
	require.Equal(t, hex.EncodeToString(digest[:]), out.Agreement.DocumentSHA256)
	require.Equal(t, pdfContentType, out.Agreement.DocumentContentType)
	require.Equal(t, 1, out.Agreement.TemplateVersion)

	replay, err := h.uc.GenerateAgreement(ctx, input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, out.Agreement.ID, replay.Agreement.ID)
	require.Len(t, h.renderer.calls, 1, "a replay must not render again")
	require.Len(t, h.store.objects, 1)

	changed := input
	changed.RequiredAcceptanceCount = 2

	_, err = h.uc.GenerateAgreement(ctx, changed)
	requireCode(t, err, cerr.CodeIdempotencyConflict)
}

func TestGenerateAgreementValidation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	merchantID := model.MerchantProfileID(uuid.New())

	tests := map[string]func(*GenerateInput){
		"no command id":     func(in *GenerateInput) { in.CommandID = uuid.Nil },
		"no party":          func(in *GenerateInput) { in.MerchantProfileID = nil },
		"zero acceptances":  func(in *GenerateInput) { in.RequiredAcceptanceCount = 0 },
		"limit on merchant": func(in *GenerateInput) { in.GuaranteedLimitMinor = 5 },
		"missing plan":      func(in *GenerateInput) { in.MerchantTerms.PlanIDs = nil },
		"duplicate channel": func(in *GenerateInput) {
			in.MerchantTerms.Channels = []model.PurchaseChannel{model.OnlinePurchaseChannel, model.OnlinePurchaseChannel}
		},
	}

	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			input := merchantGenerateInput(h, merchantID, 1)
			mutate(&input)

			_, err := h.uc.GenerateAgreement(ctx, input)
			requireCode(t, err, cerr.CodeInvalidArgument)
		})
	}

	input := merchantGenerateInput(h, merchantID, 1)
	input.TemplateCode = "missing"

	_, err := h.uc.GenerateAgreement(ctx, input)
	requireCode(t, err, cerr.CodeResourceNotFound)

	require.Empty(t, h.store.objects, "no document is stored for rejected input")
}

func TestGenerateAgreementFailsClosedWhenStorageDisabled(t *testing.T) {
	h := newHarness(t)
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	h.store.disabled = true

	_, err := h.uc.GenerateAgreement(context.Background(), merchantGenerateInput(h, model.MerchantProfileID(uuid.New()), 1))
	requireCode(t, err, cerr.CodeServiceUnavailable)
	require.Len(t, h.agreements.agreements, 1, "an unissued draft remains for retry")
}

func TestGenerateAgreementRendererFailure(t *testing.T) {
	h := newHarness(t)
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	h.renderer.err = errors.New("chrome crashed")

	_, err := h.uc.GenerateAgreement(context.Background(), merchantGenerateInput(h, model.MerchantProfileID(uuid.New()), 1))
	requireCode(t, err, cerr.CodeServiceUnavailable)
	require.Len(t, h.agreements.agreements, 1)
}

func TestAcceptRejectsWrongHashAndVersion(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	generated, merchantID := h.merchantAgreement(t, 1)
	signer := model.SubjectID(uuid.New())
	h.approvedAuthority(t, signer, model.MerchantAgreementPartyType, merchantID.UUID())

	_, err := h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          signer,
		DocumentSHA256:  strings.Repeat("a", 64),
		TemplateVersion: generated.Agreement.TemplateVersion,
	})
	requireCode(t, err, cerr.CodeConflict)

	_, err = h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          signer,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion + 1,
	})
	requireCode(t, err, cerr.CodeConflict)

	require.Empty(t, h.agreements.acceptances)

	got, err := h.uc.GetAgreement(ctx, generated.Agreement.ID)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, got.Agreement.Status)
}

func TestAcceptFailsClosedWithoutValidSigningAuthority(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	generated, merchantID := h.merchantAgreement(t, 1)
	accept := func(signer model.SubjectID) (Output, error) {
		return h.accept(ctx, AcceptInput{
			CommandID:       uuid.New(),
			AgreementID:     generated.Agreement.ID,
			Signer:          signer,
			DocumentSHA256:  generated.Agreement.DocumentSHA256,
			TemplateVersion: generated.Agreement.TemplateVersion,
		})
	}

	t.Run("no authority at all", func(t *testing.T) {
		_, err := accept(model.SubjectID(uuid.New()))
		requireCode(t, err, cerr.CodeForbidden)
	})

	t.Run("authority for another party", func(t *testing.T) {
		signer := model.SubjectID(uuid.New())
		h.approvedAuthority(t, signer, model.MerchantAgreementPartyType, uuid.New())

		_, err := accept(signer)
		requireCode(t, err, cerr.CodeForbidden)
	})

	t.Run("authority not approved", func(t *testing.T) {
		signer := model.SubjectID(uuid.New())
		h.authorities.add(model.SigningAuthority{
			SubjectID: signer,
			PartyType: model.MerchantAgreementPartyType,
			PartyID:   merchantID.UUID(),
			ValidFrom: h.now.Add(-time.Hour),
			Status:    model.PendingReviewSigningAuthorityStatus,
		})

		_, err := accept(signer)
		requireCode(t, err, cerr.CodeForbidden)
	})

	t.Run("authority window ended", func(t *testing.T) {
		signer := model.SubjectID(uuid.New())
		expired := h.now.Add(-time.Minute)
		h.authorities.add(model.SigningAuthority{
			SubjectID:         signer,
			PartyType:         model.MerchantAgreementPartyType,
			PartyID:           merchantID.UUID(),
			ValidFrom:         h.now.Add(-48 * time.Hour),
			ValidTo:           &expired,
			EvidenceReference: "x",
			Status:            model.ApprovedSigningAuthorityStatus,
		})

		_, err := accept(signer)
		requireCode(t, err, cerr.CodeForbidden)
	})

	require.Empty(t, h.agreements.acceptances)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, h.agreements.agreements[generated.Agreement.ID].Status)
}

func TestAcceptMultipleSignersActivatesAtRequiredCount(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	generated, merchantID := h.merchantAgreement(t, 2)
	first := model.SubjectID(uuid.New())
	second := model.SubjectID(uuid.New())
	h.approvedAuthority(t, first, model.MerchantAgreementPartyType, merchantID.UUID())
	h.approvedAuthority(t, second, model.MerchantAgreementPartyType, merchantID.UUID())

	firstInput := AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          first,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
		Evidence:        []byte(`{"locale":"fa"}`),
	}

	out, err := h.accept(ctx, firstInput)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, out.Agreement.Status)
	require.NotNil(t, out.Acceptance)
	require.Nil(t, out.Decision, "no decision before the last required acceptance")

	replay, err := h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          first,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
	})
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, out.Acceptance.ID, replay.Acceptance.ID)
	require.Len(t, h.agreements.acceptances, 1, "the same signer never counts twice")

	last, err := h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          second,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
	})
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, last.Agreement.Status)
	require.NotNil(t, last.Decision)
	require.Equal(t, model.AgreementActivatedDecisionReason, lastReason(h.decisions))
	require.True(t, last.Agreement.IsEffectiveAt(h.now))

	_, err = h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          model.SubjectID(uuid.New()),
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
	})
	requireCode(t, err, cerr.CodeConflict)

	detail, err := h.uc.GetAgreement(ctx, generated.Agreement.ID)
	require.NoError(t, err)
	require.Len(t, detail.Acceptances, 2)
}

func TestAcceptCommandIDReuseWithDifferentSignerConflicts(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	generated, merchantID := h.merchantAgreement(t, 1)
	first := model.SubjectID(uuid.New())
	second := model.SubjectID(uuid.New())
	h.approvedAuthority(t, first, model.MerchantAgreementPartyType, merchantID.UUID())
	h.approvedAuthority(t, second, model.MerchantAgreementPartyType, merchantID.UUID())

	commandID := uuid.New()
	input := AcceptInput{
		CommandID:       commandID,
		AgreementID:     generated.Agreement.ID,
		Signer:          first,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
	}

	_, err := h.accept(ctx, input)
	require.NoError(t, err)

	replay, err := h.accept(ctx, input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)

	input.Signer = second

	_, err = h.accept(ctx, input)
	requireCode(t, err, cerr.CodeIdempotencyConflict)
}

func TestDocumentIsImmutableAfterAcceptance(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	template := h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	generated, merchantID := h.merchantAgreement(t, 1)
	signer := model.SubjectID(uuid.New())
	h.approvedAuthority(t, signer, model.MerchantAgreementPartyType, merchantID.UUID())

	before, err := h.uc.GetDocument(ctx, generated.Agreement.ID)
	require.NoError(t, err)
	require.Equal(t, generated.Agreement.DocumentSHA256, before.SHA256)

	// A later template version with different wording must not affect the
	// already generated document.
	h.publishAndActivate(t, template.ID, `<html><body>NEW WORDING {{.Party.name}}</body></html>`)

	_, err = h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          signer,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
	})
	require.NoError(t, err)

	after, err := h.uc.GetDocument(ctx, generated.Agreement.ID)
	require.NoError(t, err)
	require.Equal(t, before.Content, after.Content, "the historical blob is served, never a re-render")
	require.NotContains(t, string(after.Content), "NEW WORDING")
	require.Len(t, h.renderer.calls, 1, "reading a document never renders")

	stored := h.agreements.agreements[generated.Agreement.ID]
	require.Equal(t, generated.Agreement.DocumentSHA256, stored.DocumentSHA256)
	require.Equal(t, generated.Agreement.DocumentStorageKey, stored.DocumentStorageKey)
	require.Equal(t, generated.Agreement.TemplateVersion, stored.TemplateVersion)

	// The repository guard rejects any document change once accepted.
	_, err = h.agreements.Tx(nil).UpdateDocument(ctx, repo.UpdateAgreementDocumentParams{
		ID:                 generated.Agreement.ID,
		DocumentStorageKey: "agreements/other.pdf",
		DocumentSHA256:     strings.Repeat("b", 64),
	})
	requireCode(t, err, cerr.CodeConflict)

	// A new generation uses the new version and a distinct document.
	next, err := h.uc.GenerateAgreement(ctx, merchantGenerateInput(h, model.MerchantProfileID(uuid.New()), 1))
	require.NoError(t, err)
	require.Equal(t, 2, next.Agreement.TemplateVersion)
	require.NotEqual(t, generated.Agreement.DocumentSHA256, next.Agreement.DocumentSHA256)
}

func TestGetDocumentDetectsTampering(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	generated, _ := h.merchantAgreement(t, 1)

	key := h.store.onlyKey(t)
	h.store.objects[key] = append([]byte("%PDF-1.7 tampered "), h.store.objects[key]...)

	_, err := h.uc.GetDocument(ctx, generated.Agreement.ID)
	requireCode(t, err, cerr.CodeInternalError)

	delete(h.store.objects, key)

	_, err = h.uc.GetDocument(ctx, generated.Agreement.ID)
	requireCode(t, err, cerr.CodeInternalError)
}

func TestExpireAndTerminate(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)

	validTo := h.now.Add(24 * time.Hour)
	merchantID := model.MerchantProfileID(uuid.New())
	input := merchantGenerateInput(h, merchantID, 1)
	input.ValidTo = &validTo

	generated, err := h.uc.GenerateAgreement(ctx, input)
	require.NoError(t, err)

	signer := model.SubjectID(uuid.New())
	h.approvedAuthority(t, signer, model.MerchantAgreementPartyType, merchantID.UUID())

	_, err = h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     generated.Agreement.ID,
		Signer:          signer,
		DocumentSHA256:  generated.Agreement.DocumentSHA256,
		TemplateVersion: generated.Agreement.TemplateVersion,
	})
	require.NoError(t, err)

	_, err = h.uc.Expire(ctx, LifecycleInput{CommandID: uuid.New(), AgreementID: generated.Agreement.ID, Actor: h.admin})
	requireCode(t, err, cerr.CodeConflict)

	// Move business time past the validity window.
	later := h.newUseCase(t, h.store, model.DevelopmentRuntimeEnvironment)
	later.clock = fixedClock(validTo.Add(time.Second))

	expireInput := LifecycleInput{CommandID: uuid.New(), AgreementID: generated.Agreement.ID, Actor: h.admin}

	expired, err := later.Expire(ctx, expireInput)
	require.NoError(t, err)
	require.Equal(t, model.ExpiredAgreementStatus, expired.Agreement.Status)
	require.Equal(t, model.AgreementExpiredDecisionReason, lastReason(h.decisions))

	replay, err := later.Expire(ctx, expireInput)
	require.NoError(t, err)
	require.True(t, replay.Replayed)

	_, err = later.Terminate(ctx, LifecycleInput{CommandID: uuid.New(), AgreementID: generated.Agreement.ID, Actor: h.admin})
	requireCode(t, err, cerr.CodeConflict)

	// A pending agreement can be terminated with an extra reviewer code.
	pending, _ := h.merchantAgreement(t, 1)

	terminated, err := h.uc.Terminate(ctx, LifecycleInput{
		CommandID:   uuid.New(),
		AgreementID: pending.Agreement.ID,
		Actor:       h.admin,
		ReasonCodes: []string{"LEGAL_REQUEST"},
	})
	require.NoError(t, err)
	require.Equal(t, model.TerminatedAgreementStatus, terminated.Agreement.Status)
	require.Equal(t, "AGREEMENT_TERMINATED,LEGAL_REQUEST", lastReason(h.decisions))

	_, err = h.accept(ctx, AcceptInput{
		CommandID:       uuid.New(),
		AgreementID:     pending.Agreement.ID,
		Signer:          signer,
		DocumentSHA256:  pending.Agreement.DocumentSHA256,
		TemplateVersion: pending.Agreement.TemplateVersion,
	})
	requireCode(t, err, cerr.CodeConflict)
}

type changingIssuanceEvidence struct {
	fixtureGenerationSource
	calls int
}

func (s *changingIssuanceEvidence) RevalidateMerchantLegalEvidence(context.Context, GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	s.calls++
	if s.calls >= 2 {
		return 0, cerr.Conflict(errors.New("legal evidence changed"))
	}

	return 1, nil
}

func TestGenerateDoesNotIssueOrReuseDocumentAfterEvidenceChanges(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)
	source := &changingIssuanceEvidence{}
	h.uc.generationSource = source
	input := merchantGenerateInput(h, model.MerchantProfileID(uuid.New()), 1)
	out, err := h.uc.GenerateAgreement(ctx, input)
	requireCode(t, err, cerr.CodeConflict)
	require.True(t, out.Agreement.ID.IsZero())
	require.Equal(t, 2, source.calls)
	require.Len(t, h.renderer.calls, 1)
	for _, draft := range h.agreements.agreements {
		require.Equal(t, model.DraftAgreementStatus, draft.Status)
		require.Empty(t, draft.DocumentStorageKey)
	}

	out, err = h.uc.GenerateAgreement(ctx, input)
	requireCode(t, err, cerr.CodeConflict)
	require.True(t, out.Agreement.ID.IsZero())
	require.Equal(t, 3, source.calls)
	require.Len(t, h.renderer.calls, 1, "an invalid reserved draft must not render again")
}
