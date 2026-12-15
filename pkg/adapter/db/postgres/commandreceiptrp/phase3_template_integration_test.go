//go:build development && integration

package commandreceiptrp_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/noop"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/signingauthorityrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	storagenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/objectstorage/noop"
	pdfnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestPhase3AgreementTemplateReceiptsDoNotRestoreOldActivation(t *testing.T) {
	ctx, pool := runtimePool(t)
	clock := adapterclock.NewFixed(time.Date(
		2026,
		12,
		8,
		0,
		0,
		0,
		0,
		time.UTC,
	), time.UTC)
	service := func() *agreementuc.UseCase {
		t.Helper()
		uc, err := agreementuc.New(
			pool,
			agreementrp.New(),
			creditaccountrp.NewGuaranteeRepo(),
			signingauthorityrp.New(),
			decisionrp.New(),
			storagenoop.New(),
			pdfnoop.New(),
			uuidgen.New(),
			sha256fingerprint.New(),
			clock,
			model.DevelopmentRuntimeEnvironment,
			merchantprofilerp.New(),
			commandreceiptrp.New(),
			generationDisabled{},
			merchantnoop.NewReferenceClient(),
			merchantreferenceversionrp.New(),
		)
		require.NoError(t, err)
		return uc
	}
	a, b := service(), service()
	actor := model.SubjectID(uuid.New())
	create := agreementuc.CreateTemplateInput{CommandID: uuid.New(), Actor: actor, Code: "receipt_template_" + suffix(), Name: "Receipt fixture", AgreementType: model.MerchantCooperationAgreementType}
	type creation struct {
		obj model.AgreementTemplate
		err error
	}
	ready, done := make(chan struct{}), make(chan creation, 2)
	for _, svc := range []*agreementuc.UseCase{a, b} {
		go func() {
			<-ready
			out, err := svc.CreateTemplate(ctx, create)
			done <- creation{out, err}
		}()
	}

	close(ready)
	one, two := <-done, <-done
	require.NoError(t, one.err)
	require.NoError(t, two.err)
	template := one.obj
	equalJSON(t, template, two.obj)
	activate := func(body string) (agreementuc.ActivateTemplateInput, model.AgreementTemplate) {
		t.Helper()
		version, err := a.CreateVersion(ctx, agreementuc.CreateVersionInput{CommandID: uuid.New(), Actor: actor, TemplateID: template.ID, HTMLBody: body})
		require.NoError(t, err)
		pub := agreementuc.PublishVersionInput{CommandID: uuid.New(), Actor: actor, TemplateID: template.ID, Version: version.Version}
		published, err := a.PublishVersion(ctx, pub)
		require.NoError(t, err)
		old, err := b.PublishVersion(ctx, pub)
		require.NoError(t, err)
		equalJSON(t, published, old)
		command := agreementuc.ActivateTemplateInput{CommandID: uuid.New(), Actor: actor, TemplateID: template.ID, Version: version.Version}
		changed, err := a.ActivateTemplate(ctx, command)
		require.NoError(t, err)
		return command, changed
	}
	first, activated := activate("<p>Version 1</p>")
	_, latest := activate("<p>Version 2</p>")
	replayed, err := b.ActivateTemplate(ctx, first)
	require.NoError(t, err)
	equalJSON(t, activated, replayed)
	now, err := a.GetTemplate(ctx, template.ID)
	require.NoError(t, err)
	require.Equal(t, latest.CurrentVersion, now.CurrentVersion)
	first.Scope.TenantID = model.TenantID(uuid.New())
	_, err = a.ActivateTemplate(ctx, first)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

// generationDisabled explicitly rejects issuance in tests unrelated to document generation.
type generationDisabled struct{}

func (generationDisabled) ResolveParties(context.Context, agreementuc.GenerateInput) (model.AgreementPartySnapshot, error) {
	return model.AgreementPartySnapshot{}, errors.New("agreement generation is not part of this test")
}

func (generationDisabled) MerchantCommercialTerms(
	context.Context,
	repo.Tx,
	agreementuc.GenerateInput,
	model.AgreementPartySnapshot,
) (model.MerchantAgreementTerms, error) {
	return model.MerchantAgreementTerms{}, errors.New("agreement generation is not part of this test")
}

// This package does not exercise the generation workflow.
func (generationDisabled) RevalidateMerchantLegalEvidence(context.Context, agreementuc.GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	return 0, errors.New("agreement generation is not part of this test")
}

func (generationDisabled) RequireCurrentMerchantIssuance(context.Context, repo.Tx, model.MerchantProfileID, model.AgreementPartySnapshot, int64) error {
	return errors.New("agreement generation is not part of this test")
}
