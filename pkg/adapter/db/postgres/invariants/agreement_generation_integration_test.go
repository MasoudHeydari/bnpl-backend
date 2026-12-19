//go:build development && integration

package invariants

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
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
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

type generationFixtureParties struct{}

func (generationFixtureParties) ResolveParties(context.Context, agreementuc.GenerateInput) (model.AgreementPartySnapshot, error) {
	return model.AgreementPartySnapshot{Schema: model.AgreementSnapshotVersion, Name: "Guarantor fixture",
		Counterparty: model.AgreementPartyFacts{
			LegalName: "Guarantor fixture", RegistrationID: "legal-fixture-1", ExternalID: "test-organization",
			Source: "identity_organization", SourceRevision: 2,
		},
		Issuer: model.AgreementPartyFacts{
			LegalName: "Issuer fixture", RegistrationID: "legal-fixture-2", ExternalID: "test-issuer",
			Source: "bnpl_issuer_configuration", SourceRevision: 1,
		},
	}, nil
}

func (generationFixtureParties) MerchantCommercialTerms(context.Context, repo.Tx, agreementuc.GenerateInput, model.AgreementPartySnapshot) (model.MerchantAgreementTerms, error) {
	return model.MerchantAgreementTerms{}, errors.New("fixture only signs a guarantee")
}

type generationFixtureRenderer struct {
	mu      sync.Mutex
	calls   []string
	ready   chan<- struct{}
	release <-chan struct{}
}

func (r *generationFixtureRenderer) RenderHTML(ctx context.Context, html string) ([]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, html)
	ready, release := r.ready, r.release
	r.mu.Unlock()
	if ready != nil {
		select {
		case ready <- struct{}{}:

		case <-ctx.Done():
			return nil, ctx.Err()
		}

		select {
		case <-release:

		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	// The PDF transport is a controlled fixture; real Gotenberg is tested separately.
	prefix := "%PDF-1.7\n" + html + "\n"
	return []byte(fmt.Sprintf("%sxref\n0 1\n0000000000 65535 f \ntrailer\n<</Size 1/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", prefix, len(prefix))), nil
}

type generationBlob struct {
	data []byte
	info objectstorage.ObjectInfo
}

type generationFixtureStorage struct {
	mu     sync.Mutex
	values map[string]generationBlob
}

func (s *generationFixtureStorage) PutIfAbsent(_ context.Context, key string, reader io.Reader, size int64, opts objectstorage.PutOptions) (objectstorage.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.values[key]; ok {
		return objectstorage.ObjectInfo{}, objectstorage.ErrExists
	}

	data, err := io.ReadAll(reader)
	if err != nil {
		return objectstorage.ObjectInfo{}, err
	}

	info := objectstorage.ObjectInfo{Size: size, ContentType: opts.ContentType, Metadata: opts.Metadata}
	s.values[key] = generationBlob{data: data, info: info}
	return info, nil
}

func (s *generationFixtureStorage) Get(_ context.Context, key string) (io.ReadCloser, objectstorage.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.values[key]
	if !ok {
		return nil, objectstorage.ObjectInfo{}, objectstorage.ErrNotFound
	}

	return io.NopCloser(bytes.NewReader(entry.data)), entry.info, nil
}

func (s *generationFixtureStorage) Head(ctx context.Context, key string) (objectstorage.ObjectInfo, error) {
	object, info, err := s.Get(ctx, key)
	if err == nil {
		_ = object.Close()
	}

	return info, err
}

func (s *generationFixtureStorage) Close() error { return nil }

func TestPostgreSQLAgreementGenerationRecoversAfterArtifactWrittenAndFinalizeRollsBack(t *testing.T) {
	f := newFixture(t, true)
	_, _, rawPartnerID, _ := seedPeriodFixture(t, f)
	partner := model.BusinessPartnerID(rawPartnerID)
	templateID, actor := uuid.New(), model.SubjectID(uuid.New())
	command := uuid.New()
	now := time.Date(
		2026,
		time.December,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	f.exec(t, `INSERT INTO agreement_templates(id,code,agreement_type,name,status,current_version,created_by)
	  VALUES($1,'generation_fixture','organizational_credit_guarantee','Fixture','active',1,$2)`, templateID, actor)
	f.exec(
		t,
		`INSERT INTO agreement_template_versions(template_id,version,html_body,published_at,published_by,created_by)
	  VALUES($1,1,'<html><body>PINNED_V1 {{.Party.name}}</body></html>',$2,$3,$3)`,
		templateID,
		now.Add(-time.Hour),
		actor,
	)

	// Make the actual finalizing DB transaction fail, after the renderer and
	// object store have succeeded. The short reservation transaction commits.
	f.exec(t, `ALTER TABLE agreements ADD CONSTRAINT generation_fixture_fail_finalize
		CHECK (generation_command_id IS NULL OR status <> 'pending_acceptance')`)
	store := &generationFixtureStorage{values: make(map[string]generationBlob)}
	renderer := &generationFixtureRenderer{}
	receipts := commandreceiptrp.New()
	use, err := agreementuc.New(
		f.pool,
		agreementrp.New(),
		creditaccountrp.NewGuaranteeRepo(),
		signingauthorityrp.New(),
		decisionrp.New(),
		store,
		renderer,
		uuidgen.New(),
		sha256fingerprint.New(),
		adapterclock.NewFixed(now, time.UTC),
		model.DevelopmentRuntimeEnvironment,
		merchantprofilerp.New(),
		receipts,
		generationFixtureParties{},
		merchantnoop.NewReferenceClient(),
		merchantreferenceversionrp.New(),
	)
	require.NoError(t, err)

	input := agreementuc.GenerateInput{CommandID: command, TemplateCode: "generation_fixture",
		AgreementType: model.OrganizationalCreditGuaranteeAgreementType, BusinessPartnerID: &partner,
		GuaranteedLimitCurrency: model.IRRCurrency, GuaranteedLimitMinor: 1234567,
		RequiredAcceptanceCount: 1, Actor: actor}
	_, err = use.GenerateAgreement(f.ctx, input)
	require.ErrorContains(t, err, "generation_fixture_fail_finalize")
	require.Len(t, store.values, 1)
	require.Len(t, renderer.calls, 1)
	require.Contains(t, renderer.calls[0], "1234567")
	require.Contains(t, renderer.calls[0], "PINNED_V1")
	var id uuid.UUID
	var status, key string
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT id, status, document_storage_key FROM agreements WHERE generation_command_id = $1`, command).Scan(&id, &status, &key))
	require.Equal(t, "draft", status)
	require.Empty(t, key)
	var receiptCount int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM admin_command_receipts WHERE command_id = $1`, command).Scan(&receiptCount))
	require.Zero(t, receiptCount)

	f.exec(t, `ALTER TABLE agreements DROP CONSTRAINT generation_fixture_fail_finalize`)
	f.exec(
		t,
		`INSERT INTO agreement_template_versions(template_id,version,html_body,published_at,published_by,created_by)
	  VALUES($1,2,'<html><body>CHANGED_V2</body></html>',$2,$3,$3)`,
		templateID,
		now,
		actor,
	)
	f.exec(t, `UPDATE agreement_templates SET current_version=2 WHERE id=$1`, templateID)
	out, err := use.GenerateAgreement(f.ctx, input)
	require.NoError(t, err)
	require.Equal(t, id, out.Agreement.ID.UUID())
	require.Equal(t, model.PendingAcceptanceAgreementStatus, out.Agreement.Status)
	require.Equal(t, 1, out.Agreement.TemplateVersion)
	require.Nil(t, out.Decision)
	require.Len(t, renderer.calls, 1, "recovery reuses the validated original artifact")
	require.Len(t, store.values, 1)
	document, err := use.GetDocument(f.ctx, out.Agreement.ID)
	require.NoError(t, err)
	require.Contains(t, string(document.Content), "PINNED_V1")
	require.NotContains(t, string(document.Content), "CHANGED_V2")

	replay, err := use.GenerateAgreement(f.ctx, input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, document.SHA256, replay.Agreement.DocumentSHA256)
	input.GuaranteedLimitMinor++
	_, err = use.GenerateAgreement(f.ctx, input)
	require.ErrorContains(t, err, "different command")

	// Two independent agreement worker invocations reach rendering outside
	// the DB transaction. Their reservation identifies the same single row.
	ready, release := make(chan struct{}, 2), make(chan struct{})
	renderer.ready, renderer.release = ready, release
	input.CommandID = uuid.New()
	type workerResult struct {
		out agreementuc.Output
		err error
	}
	done := make(chan workerResult, 2)
	for range 2 {
		go func() {
			got, err := use.GenerateAgreement(f.ctx, input)
			done <- workerResult{out: got, err: err}
		}()
	}

	for range 2 {
		select {
		case <-ready:

		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		}
	}

	close(release)
	first, second := <-done, <-done
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.Equal(t, first.out.Agreement.ID, second.out.Agreement.ID)
	require.Equal(t, first.out.Agreement.DocumentSHA256, second.out.Agreement.DocumentSHA256)
	require.NotEqual(t, first.out.Replayed, second.out.Replayed)
	require.Len(t, store.values, 2, "the next command added exactly one object")
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM admin_command_receipts WHERE command_id = $1`, input.CommandID).Scan(&receiptCount))
	require.Equal(t, 1, receiptCount)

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

// This fixture deliberately supplies deterministic local legal evidence.
func (generationFixtureParties) RevalidateMerchantLegalEvidence(context.Context, agreementuc.GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	return 1, nil
}

func (generationFixtureParties) RequireCurrentMerchantIssuance(context.Context, repo.Tx, model.MerchantProfileID, model.AgreementPartySnapshot, int64) error {
	return nil
}

// This package does not exercise the generation workflow.
func (generationDisabled) RevalidateMerchantLegalEvidence(context.Context, agreementuc.GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	return 0, errors.New("agreement generation is not part of this test")
}

func (generationDisabled) RequireCurrentMerchantIssuance(context.Context, repo.Tx, model.MerchantProfileID, model.AgreementPartySnapshot, int64) error {
	return errors.New("agreement generation is not part of this test")
}
