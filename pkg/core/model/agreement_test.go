package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const testDocumentSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func validCooperationAgreement() model.Agreement {
	merchantProfileID := model.MerchantProfileID(uuid.New())

	return model.Agreement{
		ID:                      model.AgreementID(uuid.New()),
		AgreementType:           model.MerchantCooperationAgreementType,
		TemplateID:              model.AgreementTemplateID(uuid.New()),
		TemplateVersion:         1,
		PartyType:               model.MerchantAgreementPartyType,
		MerchantProfileID:       &merchantProfileID,
		Status:                  model.DraftAgreementStatus,
		PartySnapshot:           json.RawMessage(`{}`),
		TermsSnapshot:           json.RawMessage(`{}`),
		GuaranteedLimitCurrency: model.IRRCurrency,
		DocumentContentType:     "application/pdf",
		RequiredAcceptanceCount: 1,
		CreatedBy:               model.SubjectID(uuid.New()),
	}
}

func validGuaranteeAgreement() model.Agreement {
	businessPartnerID := model.BusinessPartnerID(uuid.New())

	agreement := validCooperationAgreement()
	agreement.AgreementType = model.OrganizationalCreditGuaranteeAgreementType
	agreement.PartyType = model.BusinessPartnerAgreementPartyType
	agreement.MerchantProfileID = nil
	agreement.BusinessPartnerID = &businessPartnerID
	agreement.GuaranteedLimitMinor = 5_000_000

	return agreement
}

func TestAgreementTypeAndPartyType(t *testing.T) {
	t.Parallel()

	require.True(t, model.MerchantCooperationAgreementType.IsValid())
	require.True(t, model.OrganizationalCreditGuaranteeAgreementType.IsValid())
	require.False(t, model.AgreementType("loan").IsValid())

	require.Equal(t, model.MerchantAgreementPartyType, model.MerchantCooperationAgreementType.PartyType())
	require.Equal(t, model.BusinessPartnerAgreementPartyType, model.OrganizationalCreditGuaranteeAgreementType.PartyType())
	require.Empty(t, model.AgreementType("loan").PartyType())

	require.True(t, model.MerchantAgreementPartyType.IsValid())
	require.True(t, model.BusinessPartnerAgreementPartyType.IsValid())
	require.False(t, model.AgreementPartyType("customer").IsValid())
}

func TestAgreementStatusCanTransitionTo(t *testing.T) {
	t.Parallel()

	const (
		draft      = model.DraftAgreementStatus
		pending    = model.PendingAcceptanceAgreementStatus
		active     = model.ActiveAgreementStatus
		suspended  = model.SuspendedAgreementStatus
		expired    = model.ExpiredAgreementStatus
		terminated = model.TerminatedAgreementStatus
	)

	allowed := map[model.AgreementStatus][]model.AgreementStatus{
		draft:      {pending, terminated},
		pending:    {active, terminated},
		active:     {suspended, expired, terminated},
		suspended:  {active, expired, terminated},
		expired:    {},
		terminated: {},
	}

	all := []model.AgreementStatus{draft, pending, active, suspended, expired, terminated}

	for from, targets := range allowed {
		permitted := make(map[model.AgreementStatus]bool, len(targets))
		for _, target := range targets {
			permitted[target] = true
		}

		for _, to := range all {
			if from == to {
				continue
			}

			require.Equalf(t, permitted[to], from.CanTransitionTo(to), "%s -> %s", from, to)
		}
	}

	require.True(t, expired.IsTerminal())
	require.True(t, terminated.IsTerminal())
	require.False(t, active.IsTerminal())
	require.False(t, model.AgreementStatus("signed").IsValid())
}

func TestAgreementValidate(t *testing.T) {
	t.Parallel()

	require.NoError(t, validCooperationAgreement().Validate())
	require.NoError(t, validGuaranteeAgreement().Validate())

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		base    func() model.Agreement
		mutate  func(*model.Agreement)
		wantErr error
	}{
		{
			name:    "unknown type",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.AgreementType = "loan" },
			wantErr: model.ErrInvalidAgreementType,
		},
		{
			name:    "unknown status",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.Status = "signed" },
			wantErr: model.ErrInvalidAgreementStatus,
		},
		{
			name:    "unknown party type",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.PartyType = "customer" },
			wantErr: model.ErrInvalidAgreementPartyType,
		},
		{
			name:    "zero template",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.TemplateID = model.AgreementTemplateID{} },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "non-positive template version",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.TemplateVersion = 0 },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "cooperation with business partner party",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.PartyType = model.BusinessPartnerAgreementPartyType },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "guarantee with merchant party",
			base:    validGuaranteeAgreement,
			mutate:  func(a *model.Agreement) { a.PartyType = model.MerchantAgreementPartyType },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "merchant party without merchant profile",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.MerchantProfileID = nil },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name: "merchant party with both party ids",
			base: validCooperationAgreement,
			mutate: func(a *model.Agreement) {
				id := model.BusinessPartnerID(uuid.New())
				a.BusinessPartnerID = &id
			},
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "partner party without business partner",
			base:    validGuaranteeAgreement,
			mutate:  func(a *model.Agreement) { a.BusinessPartnerID = nil },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "guarantee without limit",
			base:    validGuaranteeAgreement,
			mutate:  func(a *model.Agreement) { a.GuaranteedLimitMinor = 0 },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "guarantee limit above signed range",
			base:    validGuaranteeAgreement,
			mutate:  func(a *model.Agreement) { a.GuaranteedLimitMinor = model.MaxAmountMinor + 1 },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "cooperation with guarantee limit",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.GuaranteedLimitMinor = 1 },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "unknown guarantee currency",
			base:    validGuaranteeAgreement,
			mutate:  func(a *model.Agreement) { a.GuaranteedLimitCurrency = "XXX" },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "malformed party snapshot",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.PartySnapshot = json.RawMessage(`{`) },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "malformed terms snapshot",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.TermsSnapshot = json.RawMessage(`[`) },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "malformed document digest",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.DocumentSHA256 = strings.ToUpper(testDocumentSHA) },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "zero required acceptances",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.RequiredAcceptanceCount = 0 },
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name: "valid to not after valid from",
			base: validCooperationAgreement,
			mutate: func(a *model.Agreement) {
				to := from
				a.ValidFrom = &from
				a.ValidTo = &to
			},
			wantErr: model.ErrInvalidAgreement,
		},
		{
			name:    "missing creator",
			base:    validCooperationAgreement,
			mutate:  func(a *model.Agreement) { a.CreatedBy = model.SubjectID{} },
			wantErr: model.ErrInvalidAgreement,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			agreement := tt.base()
			tt.mutate(&agreement)

			require.ErrorIs(t, agreement.Validate(), tt.wantErr)
		})
	}
}

func TestAgreementIsEffectiveAt(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	agreement := validCooperationAgreement()
	agreement.Status = model.ActiveAgreementStatus
	agreement.ValidFrom = &from
	agreement.ValidTo = &to

	require.False(t, agreement.IsEffectiveAt(from.Add(-time.Second)))
	require.True(t, agreement.IsEffectiveAt(from))
	require.True(t, agreement.IsEffectiveAt(to.Add(-time.Second)))
	require.False(t, agreement.IsEffectiveAt(to))

	openEnded := agreement
	openEnded.ValidTo = nil
	require.True(t, openEnded.IsEffectiveAt(to.Add(100*24*time.Hour)))

	suspended := agreement
	suspended.Status = model.SuspendedAgreementStatus
	require.False(t, suspended.IsEffectiveAt(from.Add(time.Hour)))

	unbounded := validCooperationAgreement()
	unbounded.Status = model.ActiveAgreementStatus
	require.True(t, unbounded.IsEffectiveAt(from))
}

func TestAgreementHasRequiredAcceptances(t *testing.T) {
	t.Parallel()

	agreement := validCooperationAgreement()
	agreement.RequiredAcceptanceCount = 2
	agreement.DocumentSHA256 = testDocumentSHA

	signerA := model.SubjectID(uuid.New())
	signerB := model.SubjectID(uuid.New())

	acceptance := func(signer model.SubjectID) model.AgreementAcceptance {
		return model.AgreementAcceptance{
			AgreementID:     agreement.ID,
			SignerSubjectID: signer,
			DocumentSHA256:  testDocumentSHA,
			TemplateVersion: agreement.TemplateVersion,
		}
	}

	require.False(t, agreement.HasRequiredAcceptances(nil))
	require.False(t, agreement.HasRequiredAcceptances([]model.AgreementAcceptance{acceptance(signerA)}))

	t.Run("duplicate signer counts once", func(t *testing.T) {
		t.Parallel()

		require.False(t, agreement.HasRequiredAcceptances([]model.AgreementAcceptance{
			acceptance(signerA),
			acceptance(signerA),
		}))
	})

	t.Run("two distinct signers satisfy", func(t *testing.T) {
		t.Parallel()

		require.True(t, agreement.HasRequiredAcceptances([]model.AgreementAcceptance{
			acceptance(signerA),
			acceptance(signerB),
		}))
	})

	t.Run("stale document or other agreement is ignored", func(t *testing.T) {
		t.Parallel()

		stale := acceptance(signerB)
		stale.DocumentSHA256 = strings.Repeat("a", 64)

		otherVersion := acceptance(signerB)
		otherVersion.TemplateVersion = agreement.TemplateVersion + 1

		otherAgreement := acceptance(signerB)
		otherAgreement.AgreementID = model.AgreementID(uuid.New())

		for _, ignored := range []model.AgreementAcceptance{stale, otherVersion, otherAgreement} {
			require.False(t, agreement.HasRequiredAcceptances([]model.AgreementAcceptance{
				acceptance(signerA),
				ignored,
			}))
		}
	})

	t.Run("agreement without document never satisfied", func(t *testing.T) {
		t.Parallel()

		noDocument := agreement
		noDocument.DocumentSHA256 = ""

		require.False(t, noDocument.HasRequiredAcceptances([]model.AgreementAcceptance{
			acceptance(signerA),
			acceptance(signerB),
		}))
	})
}

func TestAgreementAcceptanceValidate(t *testing.T) {
	t.Parallel()

	valid := func() model.AgreementAcceptance {
		return model.AgreementAcceptance{
			ID:                 model.AgreementAcceptanceID(uuid.New()),
			AgreementID:        model.AgreementID(uuid.New()),
			SignerSubjectID:    model.SubjectID(uuid.New()),
			SigningAuthorityID: model.SigningAuthorityID(uuid.New()),
			DocumentSHA256:     testDocumentSHA,
			TemplateVersion:    1,
			AcceptedAt:         time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
			Evidence:           json.RawMessage(`{"ip":"203.0.113.1"}`),
		}
	}

	require.NoError(t, valid().Validate())

	tests := []struct {
		name   string
		mutate func(*model.AgreementAcceptance)
	}{
		{name: "zero agreement", mutate: func(a *model.AgreementAcceptance) { a.AgreementID = model.AgreementID{} }},
		{name: "zero signer", mutate: func(a *model.AgreementAcceptance) { a.SignerSubjectID = model.SubjectID{} }},
		{name: "zero authority", mutate: func(a *model.AgreementAcceptance) { a.SigningAuthorityID = model.SigningAuthorityID{} }},
		{name: "empty digest", mutate: func(a *model.AgreementAcceptance) { a.DocumentSHA256 = "" }},
		{name: "short digest", mutate: func(a *model.AgreementAcceptance) { a.DocumentSHA256 = "abc" }},
		{name: "zero template version", mutate: func(a *model.AgreementAcceptance) { a.TemplateVersion = 0 }},
		{name: "zero accepted at", mutate: func(a *model.AgreementAcceptance) { a.AcceptedAt = time.Time{} }},
		{name: "malformed evidence", mutate: func(a *model.AgreementAcceptance) { a.Evidence = json.RawMessage(`{`) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			acceptance := valid()
			tt.mutate(&acceptance)

			require.ErrorIs(t, acceptance.Validate(), model.ErrInvalidAgreementAcceptance)
		})
	}
}

func TestAgreementTemplateValidate(t *testing.T) {
	t.Parallel()

	valid := func() model.AgreementTemplate {
		return model.AgreementTemplate{
			ID:             model.AgreementTemplateID(uuid.New()),
			Code:           "merchant_cooperation_v1",
			AgreementType:  model.MerchantCooperationAgreementType,
			Name:           "Merchant cooperation",
			Status:         model.DraftAgreementTemplateStatus,
			CurrentVersion: 0,
			CreatedBy:      model.SubjectID(uuid.New()),
		}
	}

	require.NoError(t, valid().Validate())

	active := valid()
	active.Status = model.ActiveAgreementTemplateStatus
	active.CurrentVersion = 2
	require.NoError(t, active.Validate())

	tests := []struct {
		name    string
		mutate  func(*model.AgreementTemplate)
		wantErr error
	}{
		{name: "bad code", mutate: func(t *model.AgreementTemplate) { t.Code = "Bad Code" }, wantErr: model.ErrInvalidAgreementTemplate},
		{name: "bad type", mutate: func(t *model.AgreementTemplate) { t.AgreementType = "loan" }, wantErr: model.ErrInvalidAgreementType},
		{name: "blank name", mutate: func(t *model.AgreementTemplate) { t.Name = " " }, wantErr: model.ErrInvalidAgreementTemplate},
		{name: "bad status", mutate: func(t *model.AgreementTemplate) { t.Status = "live" }, wantErr: model.ErrInvalidAgreementTemplateStatus},
		{name: "negative version", mutate: func(t *model.AgreementTemplate) { t.CurrentVersion = -1 }, wantErr: model.ErrInvalidAgreementTemplate},
		{
			name:    "active without version",
			mutate:  func(t *model.AgreementTemplate) { t.Status = model.ActiveAgreementTemplateStatus },
			wantErr: model.ErrInvalidAgreementTemplate,
		},
		{name: "missing creator", mutate: func(t *model.AgreementTemplate) { t.CreatedBy = model.SubjectID{} }, wantErr: model.ErrInvalidAgreementTemplate},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			template := valid()
			tt.mutate(&template)

			require.ErrorIs(t, template.Validate(), tt.wantErr)
		})
	}
}

func TestAgreementTemplateVersionPublish(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	actor := model.SubjectID(uuid.New())

	draft := model.AgreementTemplateVersion{
		ID:         model.AgreementTemplateVersionID(uuid.New()),
		TemplateID: model.AgreementTemplateID(uuid.New()),
		Version:    1,
		HTMLBody:   "<html></html>",
		CreatedBy:  model.SubjectID(uuid.New()),
	}

	require.NoError(t, draft.Validate())
	require.False(t, draft.IsPublished())

	published, err := draft.Publish(actor, now)
	require.NoError(t, err)
	require.True(t, published.IsPublished())
	require.Equal(t, now, *published.PublishedAt)
	require.Equal(t, actor, *published.PublishedBy)
	require.NoError(t, published.Validate())
	require.False(t, draft.IsPublished(), "publish must not mutate the receiver")

	_, err = published.Publish(actor, now.Add(time.Minute))
	require.ErrorIs(t, err, model.ErrAgreementTemplateVersionImmutable)

	_, err = draft.Publish(model.SubjectID{}, now)
	require.ErrorIs(t, err, model.ErrInvalidAgreementTemplate)

	_, err = draft.Publish(actor, time.Time{})
	require.ErrorIs(t, err, model.ErrInvalidAgreementTemplate)

	half := draft
	half.PublishedAt = &now
	require.ErrorIs(t, half.Validate(), model.ErrInvalidAgreementTemplate)

	empty := draft
	empty.HTMLBody = " "
	require.ErrorIs(t, empty.Validate(), model.ErrInvalidAgreementTemplate)

	badVersion := draft
	badVersion.Version = 0
	require.ErrorIs(t, badVersion.Validate(), model.ErrInvalidAgreementTemplate)
}

func TestAgreementIDsRoundTrip(t *testing.T) {
	t.Parallel()

	agreementID := model.AgreementID(uuid.New())

	parsed, err := model.ParseAgreementID(agreementID.String())
	require.NoError(t, err)
	require.Equal(t, agreementID, parsed)

	text, err := agreementID.MarshalText()
	require.NoError(t, err)

	var decoded model.AgreementID
	require.NoError(t, decoded.UnmarshalText(text))
	require.Equal(t, agreementID, decoded)

	var scanned model.AgreementTemplateID
	require.NoError(t, scanned.Scan(uuid.New().String()))
	require.False(t, scanned.IsZero())

	_, err = model.ParseAgreementTemplateID("nope")
	require.Error(t, err)
	_, err = model.ParseAgreementTemplateVersionID("nope")
	require.Error(t, err)
	_, err = model.ParseAgreementAcceptanceID("nope")
	require.Error(t, err)
}
