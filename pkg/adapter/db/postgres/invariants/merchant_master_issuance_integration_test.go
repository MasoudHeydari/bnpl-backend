//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantonboardingdraftrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/merchanttermsfixture"
)

func TestMerchantMasterIssuanceOnlyForExactSealedDraft(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	another := insertAcceptancePointProfile(t, f)
	draftID := insertMasterIssuanceDraft(t, f, owner, true)
	unsealedID := insertMasterIssuanceDraft(t, f, another, false)
	templateID := insertOnboardingAgreementTemplate(t, f, model.MerchantMasterAgreementType)
	terms := masterIssuanceTerms(t, draftID, 2)
	party := individualMasterIssuanceParty(t, owner)
	command := uuid.New()
	params := repo.CreateAgreementParams{
		AgreementType: model.MerchantMasterAgreementType, TemplateID: templateID, TemplateVersion: 1,
		PartyType: model.MerchantAgreementPartyType, MerchantProfileID: &owner.ID, Status: model.DraftAgreementStatus,
		GuaranteedLimitCurrency: model.IRRCurrency, RequiredAcceptanceCount: 1,
		GenerationCommandID: &command, GenerationFingerprint: strings.Repeat("a", 64),
		PartySnapshot: party, TermsSnapshot: terms, CreatedBy: model.SubjectID(uuid.New()), CreatedAt: time.Now().UTC(),
	}
	create := func(params repo.CreateAgreementParams) (created model.Agreement, err error) {
		err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				agreementsQ := agreementrp.New().Tx(tx)
				created, err = agreementsQ.Create(ctx, params)
				return err
			})
		})
		return created, err
	}

	stale := params
	stale.TermsSnapshot = masterIssuanceTerms(t, draftID, 1)
	_, err := create(stale)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "requires the exact sealed merchant onboarding draft")

	wrongMerchant := params
	wrongMerchant.MerchantProfileID = &another.ID
	wrongMerchant.PartySnapshot = individualMasterIssuanceParty(t, another)
	_, err = create(wrongMerchant)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "requires the exact sealed merchant onboarding draft")

	unsealed := wrongMerchant
	unsealed.TermsSnapshot = masterIssuanceTerms(t, unsealedID, 2)
	_, err = create(unsealed)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "requires the exact sealed merchant onboarding draft")

	wrongLegalOwner := params
	wrongLegalOwner.PartySnapshot = individualMasterIssuanceParty(t, another)
	_, err = create(wrongLegalOwner)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "requires the exact sealed merchant onboarding draft")

	withCommercialTerms := params
	withCommercialTerms.TermsSnapshot = []byte(strings.TrimSuffix(string(terms), "}") + `,"merchant_terms":[]}`)
	_, err = create(withCommercialTerms)
	requireConstraint(t, err, "23514", "chk_agreements_generated_snapshot")

	withLegacyEvidence := params
	withLegacyEvidence.PartySnapshot = []byte(strings.ReplaceAll(string(party), "merchant_legal_reference_v1", "legacy"))
	_, err = create(withLegacyEvidence)
	requireConstraint(t, err, "23514", "chk_agreements_generated_snapshot")

	withStringRevision := params
	withStringRevision.TermsSnapshot = []byte(strings.ReplaceAll(string(terms), `"onboarding_draft_revision":2`, `"onboarding_draft_revision":"2"`))
	_, err = create(withStringRevision)
	requireConstraint(t, err, "23514", "chk_agreements_generated_snapshot")

	withDocument := model.AgreementID(uuid.New())
	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO agreements (
			id, agreement_type, template_id, template_version, party_type, merchant_profile_id, status,
			generation_command_id, generation_fingerprint, party_snapshot, terms_snapshot, created_by,
			document_storage_key, document_sha256
		) VALUES ($1,'merchant_master',$2,1,'merchant',$3,'pending_acceptance',gen_random_uuid(),repeat('a',64),$4,$5,
			gen_random_uuid(),'agreements/'||$1::uuid::text||'/issued.pdf',repeat('a',64))`,
		withDocument,
		params.TemplateID,
		owner.ID,
		party,
		terms,
	)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "must start as a reservation without a document")

	master, err := create(params)
	require.NoError(t, err)
	require.Empty(t, master.DocumentSHA256)
	require.Equal(t, model.DraftAgreementStatus, master.Status)

	anotherCommand := uuid.New()
	duplicate := params
	duplicate.GenerationCommandID = &anotherCommand
	_, err = create(duplicate)
	requireConstraint(t, err, "23505", "uq_agreements_master_onboarding_revision")

	// Independent point applications must share one unresolved Merchant-wide
	// initial Master, not reserve a second document while the first is pending.
	secondDraft := insertMasterIssuanceDraft(t, f, owner, true)
	secondCommand := uuid.New()
	second := params
	second.GenerationCommandID = &secondCommand
	second.TermsSnapshot = masterIssuanceTerms(t, secondDraft, 2)
	_, err = create(second)
	requireConstraint(t, err, "23505", "uq_agreements_open_initial_merchant_master")

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET terms_snapshot = '{}' WHERE id = $1", master.ID)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "issued agreement legal material is immutable")

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET status = 'pending_acceptance' WHERE id = $1", master.ID)
	requireConstraint(t, err, "23514", "")

	_, err = f.runtime.Pool.Exec(
		f.ctx,
		"UPDATE agreements SET document_storage_key = 'test/other.pdf', document_sha256 = repeat('a',64) WHERE id = $1",
		master.ID,
	)
	requireConstraint(t, err, "23514", "chk_agreements_onboarding_draft_only")

	document := repo.UpdateAgreementDocumentParams{
		ID: master.ID, DocumentStorageKey: "agreements/" + master.ID.String() + "/issued.pdf",
		DocumentSHA256: strings.Repeat("a", 64), DocumentContentType: "application/pdf", UpdatedAt: time.Now().UTC(),
	}
	publish := func(status model.AgreementStatus) (issued model.Agreement, err error) {
		err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				agreementsQ := agreementrp.New().Tx(tx)
				_, err := agreementsQ.UpdateDocument(ctx, document)
				if err != nil {
					return err
				}

				issued, err = agreementsQ.UpdateStatus(ctx, master.ID, status, nil, document.UpdatedAt)
				return err
			})
		})
		return issued, err
	}

	_, err = publish(model.ActiveAgreementStatus)
	requireConstraint(t, err, "23514", "")
	// A rejected upgrade rolls back its preceding artifact write.
	var storedStatus, storedDigest string
	err = f.runtime.Pool.QueryRow(f.ctx, "SELECT status, document_sha256 FROM agreements WHERE id = $1", master.ID).Scan(&storedStatus, &storedDigest)
	require.NoError(t, err)
	require.Equal(t, string(model.DraftAgreementStatus), storedStatus)
	require.Empty(t, storedDigest)

	issued, err := publish(model.PendingAcceptanceAgreementStatus)
	require.NoError(t, err)
	require.Equal(t, master.ID, issued.ID)
	require.Equal(t, document.DocumentSHA256, issued.DocumentSHA256)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, issued.Status)
	require.Nil(t, issued.GoverningSince)
	require.Nil(t, issued.LastDecisionID)

	// Another application can discover this same offered Master, even though
	// its immutable issuance provenance names the first draft.
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		for _, application := range []model.MerchantOnboardingDraftID{draftID, secondDraft} {
			status, err := merchantonboardingdraftrp.ReadWizardSnapshot(
				ctx,
				conn,
				owner.ExternalMerchantID,
				time.Now().UTC(),
				application,
			)
			require.NoError(t, err)
			require.NotNil(t, status.Master)
			require.Equal(t, issued.ID, status.Master.ID)
			require.Equal(t, model.PendingAcceptanceAgreementStatus, status.Master.Status)
			require.False(t, status.Master.Acknowledged)
		}

		return nil
	})
	require.NoError(t, err)

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET document_sha256 = repeat('b',64) WHERE id = $1", master.ID)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "issued agreement PDF reference is immutable")

	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO agreement_acceptances (agreement_id, signer_subject_id, signing_authority_id, document_sha256, template_version)
		 VALUES ($1,gen_random_uuid(),gen_random_uuid(),$2,1)`,
		issued.ID,
		issued.DocumentSHA256,
	)
	requireConstraint(t, err, "23514", "")
	require.ErrorContains(t, err, "V1 agreements cannot use legacy signature acceptance")

	var contractingSubject model.SubjectID
	err = f.runtime.Pool.QueryRow(f.ctx, `SELECT (party_snapshot #>> '{counterparty,merchant_legal,subject_id}')::uuid FROM agreements WHERE id=$1`, issued.ID).
		Scan(&contractingSubject)
	require.NoError(t, err)

	insertConsent := func(profile model.MerchantProfileID, digest string, actor model.SubjectID) error {
		_, err := f.runtime.Pool.Exec(
			f.ctx,
			`INSERT INTO merchant_onboarding_consents (command_id,agreement_id,merchant_profile_id,template_id,
			 template_version,document_sha256,actor_subject_id,actor_tenant_id,actor_context_id,acknowledged_at)
			 VALUES (gen_random_uuid(),$1,$2,$3,1,$4,$5,gen_random_uuid(),gen_random_uuid(),now())`,
			issued.ID, profile, templateID, digest, actor,
		)
		return err
	}
	requireConstraint(t, insertConsent(another.ID, issued.DocumentSHA256, contractingSubject), "23514", "")
	requireConstraint(t, insertConsent(owner.ID, strings.Repeat("b", 64), contractingSubject), "23514", "")
	requireConstraint(t, insertConsent(owner.ID, issued.DocumentSHA256, model.SubjectID(uuid.New())), "23514", "")
	// Use the production consent writer for a successful receipt. Its queue
	// row is atomic with consent, including rollback after both inserts.
	at := time.Now().UTC().Truncate(time.Microsecond)
	accepted := model.MerchantOnboardingConsent{
		CommandID: uuid.New(), Agreement: model.PointOfferAgreementFreeze{
			ID: issued.ID, TemplateID: templateID, TemplateVersion: 1, DocumentSHA256: issued.DocumentSHA256,
		},
		MerchantProfileID: owner.ID, Actor: contractingSubject,
		Tenant: model.TenantID(uuid.New()), Context: model.ContextID(uuid.New()), AcknowledgedAt: at,
	}
	rollback := errors.New("force consent rollback")
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementQ := agreementrp.New().Tx(tx)
			if err := agreementQ.AppendMerchantOnboardingConsent(ctx, accepted); err != nil {
				return err
			}

			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)
	var rows int
	require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_onboarding_continuations WHERE consent_command_id=$1", accepted.CommandID).Scan(&rows))
	require.Zero(t, rows)
	require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM merchant_onboarding_consents WHERE command_id=$1", accepted.CommandID).Scan(&rows))
	require.Zero(t, rows)
	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementQ := agreementrp.New().Tx(tx)
			return agreementQ.AppendMerchantOnboardingConsent(ctx, accepted)
		})
	}))

	// A crash leaves an expiring generation. A later claimant fences the
	// first worker, which must neither finalize nor overwrite its successor.
	claimAt := at.Add(time.Second)
	claim := func(now time.Time) repo.OnboardingContinuationClaim {
		t.Helper()
		var claims []repo.OnboardingContinuationClaim
		require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				var claimErr error
				claims, claimErr = merchantonboardingdraftrp.ClaimContinuations(ctx, tx, now, now.Add(time.Minute), 1)
				return claimErr
			})
		}))
		require.Len(t, claims, 1)
		require.Equal(t, accepted.CommandID, claims[0].ConsentCommandID)
		return claims[0]
	}
	first := claim(claimAt)
	secondAt := first.ClaimUntil.Add(time.Second)
	successorClaim := claim(secondAt)
	require.Equal(t, first.Generation+1, successorClaim.Generation)
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return merchantonboardingdraftrp.FinishContinuation(ctx, tx, first, secondAt, secondAt.Add(time.Minute), false)
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if err := merchantonboardingdraftrp.RequireContinuationClaim(ctx, tx, successorClaim, secondAt); err != nil {
				return err
			}

			return merchantonboardingdraftrp.FinishContinuation(ctx, tx, successorClaim, secondAt, secondAt, true)
		})
	}))
	requireConstraint(t, insertConsent(owner.ID, issued.DocumentSHA256, contractingSubject), "23505", "merchant_onboarding_consents_agreement_id_key")

	for _, statement := range []string{
		"UPDATE merchant_onboarding_consents SET document_sha256 = repeat('b',64)",
		"DELETE FROM merchant_onboarding_consents",
		"TRUNCATE merchant_onboarding_consents",
	} {
		_, err := f.runtime.Pool.Exec(f.ctx, statement)
		requireConstraint(t, err, "42501", "")
	}

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET status = 'active' WHERE id = $1", master.ID)
	requireConstraint(t, err, "23514", "")

	// A generic system decision, even one targeting the right agreement and
	// carrying the legal reason, is not independent automatic authorization.
	systemDecision := model.DecisionID(uuid.New())
	automaticCommand := uuid.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	decisionKey := "agreement:agreement.merchant_master.auto_activate.v1:" + issued.ID.String() + ":" + automaticCommand.String()
	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO decisions (id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,
		 actor_type,actor_id,decided_at,idempotency_key,idempotency_fingerprint)
		 VALUES ($1,'eligibility','agreement',$2,'approved',ARRAY['AGREEMENT_ACTIVATED'],'agreement','v1','IR',
		 'system',$3,$4,$5,'sha256:'||repeat('a',64))`,
		systemDecision,
		issued.ID,
		contractingSubject,
		now,
		decisionKey,
	)
	require.NoError(t, err)
	activateSystem := func() error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				agreementsQ := agreementrp.New().Tx(tx)
				_, err := agreementsQ.UpdateStatus(ctx, issued.ID, model.ActiveAgreementStatus, &systemDecision, now)
				return err
			})
		})
	}
	requireConstraint(t, activateSystem(), "23514", "")

	var actualConsent uuid.UUID
	err = f.runtime.Pool.QueryRow(f.ctx, `SELECT command_id FROM merchant_onboarding_consents WHERE agreement_id=$1`, issued.ID).Scan(&actualConsent)
	require.NoError(t, err)
	// A forged authorization for a different digest cannot satisfy the guard.
	badAuthorization, err := json.Marshal(map[string]any{
		"agreement_id": issued.ID, "merchant_profile_id": owner.ID, "decision_id": systemDecision,
		"consent_command_id": actualConsent, "activation_command_id": automaticCommand, "generation_command_id": command,
		"template_id": templateID, "template_version": 1, "document_sha256": strings.Repeat("b", 64),
		"actor_subject_id": contractingSubject, "tenant_id": uuid.New(), "context_id": uuid.New(), "merchant_version": 1,
	})
	require.NoError(t, err)
	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO admin_command_receipts (command_id,operation,fingerprint,result)
		 VALUES ($1,'agreement.merchant_master.auto_policy_authorization.v1',repeat('a',64),$2)`,
		systemDecision,
		badAuthorization,
	)
	require.NoError(t, err)
	requireConstraint(t, activateSystem(), "23514", "")
	testPointAnnexIssuanceEvidence(t, f, owner, master.ID)
}

func testPointAnnexIssuanceEvidence(t *testing.T, f *securityFixture, owner model.MerchantProfile, masterID model.AgreementID) {
	t.Helper()
	testPointAnnexIssuanceEvidenceForPlan(t, f, owner, masterID, 1, false)
}

func testPointAnnexIssuanceEvidenceForPlan(
	t *testing.T,
	f *securityFixture,
	owner model.MerchantProfile,
	masterID model.AgreementID,
	installmentCount int,
	initialPaymentRequired bool,
) {
	t.Helper()

	_, err := f.runtime.Pool.Exec(f.ctx, `
		WITH d AS (
		  INSERT INTO decisions (type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,
		    jurisdiction,actor_type,actor_id,decided_at)
		  VALUES ('eligibility','agreement',$1,'approved',ARRAY['AGREEMENT_ACTIVATED'],'agreement','v1',
		    'IR','admin',gen_random_uuid(),now()) RETURNING id, decided_at
		)
		UPDATE agreements SET status='active',last_decision_id=d.id,governing_since=d.decided_at,updated_at=d.decided_at
		FROM d WHERE agreements.id=$1`, masterID)
	require.NoError(t, err)

	point := insertAgreementScopePoint(t, f, owner)
	templateID := insertOnboardingAgreementTemplate(t, f, model.AcceptancePointCommercialAnnexAgreementType)
	var plan, version uuid.UUID
	err = f.admin.QueryRow(f.ctx, `
		INSERT INTO bnpl.financing_plans (code,name,credit_kind,status,current_version,created_at,updated_at)
		SELECT 'point_annex_test','Annex test',code,'active',1,now(),now()
		FROM bnpl.credit_kinds WHERE code='pay_in_installments' RETURNING id`,
	).Scan(&plan)
	require.NoError(t, err)
	err = f.admin.QueryRow(f.ctx, `
		INSERT INTO bnpl.financing_plan_versions (plan_id,version,installment_count,initial_payment_required,schedule,
		  created_by,created_at,published_by,published_at)
		VALUES ($1,1,$2,$3,$4::jsonb,gen_random_uuid(),now(),gen_random_uuid(),now()) RETURNING id`,
		plan,
		installmentCount,
		initialPaymentRequired,
		merchanttermsfixture.ScheduleJSON(model.PayInInstallmentsCreditKind, installmentCount, initialPaymentRequired),
	).Scan(&version)
	require.NoError(t, err)

	var annex model.AgreementID
	err = f.runtime.Pool.QueryRow(f.ctx, `
		INSERT INTO agreements (agreement_type,template_id,template_version,party_type,merchant_profile_id,
		  acceptance_point_id,master_agreement_id,status,party_snapshot,terms_snapshot,created_by)
		SELECT 'acceptance_point_commercial_annex',$1,1,'merchant',merchant_profile_id,$2,id,'draft',party_snapshot,
		  jsonb_build_object('point_approval_revision',1,'merchant_terms',jsonb_build_array(
		    jsonb_build_object('plan_id',$4::uuid,'plan_version_id',$5::uuid,'purchase_channel','payment_link',
		      'point_purchase_limits','{"currency":"IRR","max_purchase_amount_minor":1000000000,"max_repayment_tenure_months":12,"enable_installments":true,"enable_monthly":false,"provisioning_policy":{"id":"fixture-policy","version":"1"}}'::jsonb))),
		  gen_random_uuid() FROM agreements WHERE id=$3 RETURNING id`,
		templateID,
		point,
		masterID,
		plan,
		version,
	).Scan(&annex)
	require.NoError(t, err)

	issue := func() error {
		_, err := f.runtime.Pool.Exec(f.ctx, `
			UPDATE agreements SET status='pending_acceptance',updated_at=now(),
			  document_storage_key='agreements/'||id||'/issued.pdf',
			  document_content_type='application/pdf',document_sha256=repeat('a',64)
			WHERE id=$1`, annex)
		return err
	}
	requireConstraint(t, issue(), "23514", "point_annex_issuance_evidence")
	_, err = f.runtime.Pool.Exec(f.ctx, `
		INSERT INTO merchant_point_eligibility_history (acceptance_point_id,merchant_profile_id,financing_plan_id,
		  financing_plan_version_id,channel,revision,status,actor_subject_id,command_id,occurred_at,source)
		VALUES ($1,$2,$3,$4,'payment_link',1,'approved',gen_random_uuid(),gen_random_uuid(),now(),'administrator')`,
		point,
		owner.ID,
		plan,
		version,
	)
	require.NoError(t, err)
	require.NoError(t, issue())

	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET status='active',governing_since=now() WHERE id=$1", annex)
	requireConstraint(t, err, "23514", "")
	_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE agreements SET terms_snapshot='{}' WHERE id=$1", annex)
	requireConstraint(t, err, "23514", "")

	var signer uuid.UUID
	err = f.runtime.Pool.QueryRow(f.ctx, `
		SELECT (party_snapshot #>> '{counterparty,merchant_legal,subject_id}')::uuid FROM agreements WHERE id=$1`,
		annex,
	).Scan(&signer)
	require.NoError(t, err)
	consent := func(actor uuid.UUID) error {
		_, err := f.runtime.Pool.Exec(f.ctx, `
			INSERT INTO merchant_onboarding_consents (command_id,agreement_id,merchant_profile_id,template_id,
			 template_version,document_sha256,actor_subject_id,actor_tenant_id,actor_context_id,acknowledged_at)
			 VALUES (gen_random_uuid(),$1,$2,$3,1,repeat('a',64),$4,gen_random_uuid(),gen_random_uuid(),now())`,
			annex,
			owner.ID,
			templateID,
			actor,
		)
		return err
	}
	requireConstraint(t, consent(uuid.New()), "23514", "")
	require.NoError(t, consent(signer))

	activate := func(actor uuid.UUID) error {
		_, err := f.runtime.Pool.Exec(f.ctx, `
			WITH d AS (
			  INSERT INTO decisions (type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,
			    jurisdiction,actor_type,actor_id,decided_at)
			  VALUES ('eligibility','agreement',$1,'approved',ARRAY['AGREEMENT_ACTIVATED'],'agreement','v1',
			    'IR','admin',$2,now()) RETURNING id, decided_at
			)
			UPDATE agreements SET status='active',last_decision_id=d.id,governing_since=d.decided_at,updated_at=d.decided_at
			FROM d WHERE agreements.id=$1`, annex, actor)
		return err
	}
	requireConstraint(t, activate(signer), "23514", "")
	require.NoError(t, activate(uuid.New()))
}

func insertMasterIssuanceDraft(t *testing.T, f *securityFixture, owner model.MerchantProfile, seal bool) model.MerchantOnboardingDraftID {
	t.Helper()

	id := model.MerchantOnboardingDraftID(uuid.New())
	_, err := f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO merchant_onboarding_drafts (id, external_merchant_id, updated_by, created_at, updated_at)
		 VALUES ($1,$2,gen_random_uuid(),now(),now())`,
		id,
		owner.ExternalMerchantID,
	)
	require.NoError(t, err)

	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`UPDATE merchant_onboarding_drafts SET revision=2, selected_channel_id='social', updated_at=now(),
		 selected_channel_observation=jsonb_build_object('ID','social','ExternalMerchantID',external_merchant_id,
		 'Status','active','DestinationRevision','approved-destination') WHERE id=$1`,
		id,
	)
	require.NoError(t, err)

	if seal {
		_, err = f.runtime.Pool.Exec(
			f.ctx,
			`UPDATE merchant_onboarding_drafts SET sealed_at=now(), updated_at=now(),
			 submission_snapshot=jsonb_build_object('Schema',1,'DraftID',id,'Revision',revision,'Merchant',external_merchant_id,
			 'Channel',selected_channel_observation) WHERE id=$1`,
			id,
		)
		require.NoError(t, err)
	}

	return id
}

func masterIssuanceTerms(t *testing.T, draft model.MerchantOnboardingDraftID, revision int64) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(map[string]any{
		"schema": 1, "currency": model.IRRCurrency, "onboarding_draft_id": draft,
		"onboarding_draft_revision": revision,
	})
	require.NoError(t, err)
	return raw
}

func individualMasterIssuanceParty(t *testing.T, owner model.MerchantProfile) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(map[string]any{
		"schema": 1,
		"issuer": map[string]string{"name": "Test issuer", "registration_id": "test-reg"},
		"counterparty": map[string]any{
			"name": "Test Merchant", "source": "merchant_legal_reference_v1", "merchant_version": strconv.Itoa(3),
			"merchant_legal": map[string]string{
				"external_merchant_id": owner.ExternalMerchantID.String(), "subject_id": uuid.NewString(),
				"kind": "individual", "national_code": "1000000014", "legal_data_version": "v1",
				"evidence_reference": "verified-reference", "verified_at": time.Now().UTC().Format(time.RFC3339),
			},
		},
	})
	require.NoError(t, err)
	return raw
}
