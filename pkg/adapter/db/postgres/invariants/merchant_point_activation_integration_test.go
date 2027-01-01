//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

func TestPointActivationPersistsExactApprovedEvidence(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	masterID := insertPointActivationMaster(t, f, owner)
	testPointAnnexIssuanceEvidence(t, f, owner, masterID)

	var (
		pointID       model.MerchantAcceptancePointID
		planVersionID model.FinancingPlanVersionID
		signer        model.SubjectID
		master, annex model.PointOfferAgreementFreeze
		masterConsent uuid.UUID
		annexConsent  uuid.UUID
	)
	err := f.runtime.Pool.QueryRow(f.ctx, `
		SELECT an.acceptance_point_id, (an.terms_snapshot #>> '{merchant_terms,0,plan_version_id}')::uuid,
			mc.actor_subject_id,
			m.id, m.template_id, m.template_version, m.document_sha256, mc.command_id,
			an.id, an.template_id, an.template_version, an.document_sha256, ac.command_id
		FROM agreements m
		JOIN merchant_onboarding_consents mc ON mc.agreement_id = m.id
		JOIN agreements an ON an.master_agreement_id = m.id AND an.status = 'active'
		JOIN merchant_onboarding_consents ac ON ac.agreement_id = an.id AND ac.actor_subject_id = mc.actor_subject_id
		WHERE m.id = $1 AND m.status = 'active'`, masterID,
	).Scan(
		&pointID, &planVersionID, &signer,
		&master.ID, &master.TemplateID, &master.TemplateVersion, &master.DocumentSHA256, &masterConsent,
		&annex.ID, &annex.TemplateID, &annex.TemplateVersion, &annex.DocumentSHA256, &annexConsent,
	)
	require.NoError(t, err)

	policiesAt := time.Now().UTC().Truncate(time.Microsecond)
	commission := insertActivationPointPolicy(t, f, pointID, "merchant_commission", policiesAt)
	settlement := insertActivationPointPolicy(t, f, pointID, "merchant_settlement", policiesAt)
	selectedPlan := fixtureActivationPlan(t, f, pointID, model.PointActivationPlanEvidence{Annex: annex, AnnexConsentCommandID: annexConsent, ApprovalRevision: 1, CommissionPolicy: commission, SettlementPolicy: settlement}, policiesAt)
	siblingID := insertAgreementScopePoint(t, f, owner)
	scope := model.MerchantPointPaymentLinkScope{
		AcceptancePointID: pointID, MerchantProfileID: owner.ID, ExternalMerchantID: owner.ExternalMerchantID,
	}
	store := merchantacceptancepointrp.New()
	withTx := func(run func(context.Context, repo.Tx) error) error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, run)
		})
	}

	// Internal shadow links can use an unambiguous single governing Annex.
	// Published links always select their exact stable plan scope.
	findHead := func(point model.MerchantAcceptancePointID, plan *model.FinancingPlanID) (head model.Agreement, err error) {
		err = withTx(func(ctx context.Context, tx repo.Tx) error {
			agreementsQ := agreementrp.New().Tx(tx)
			head, err = agreementsQ.FindGoverningHead(ctx, model.Agreement{
				AgreementType:     model.AcceptancePointCommercialAnnexAgreementType,
				MerchantProfileID: &owner.ID, AcceptancePointID: &point, AnnexPlanID: plan,
			})
			return err
		})
		return head, err
	}
	head, err := findHead(pointID, nil)
	require.NoError(t, err)
	require.Equal(t, annex.ID, head.ID)
	head, err = findHead(pointID, &selectedPlan.PlanID)
	require.NoError(t, err)
	require.Equal(t, annex.ID, head.ID)
	_, err = findHead(siblingID, nil)
	require.Error(t, err)
	wrongPlan := model.FinancingPlanID(uuid.New())
	_, err = findHead(pointID, &wrongPlan)
	require.Error(t, err)

	var expected model.PointActivationEvidence
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		pointsQ := store.Tx(tx)
		point, err := pointsQ.GetByID(ctx, owner.ID, pointID)
		if err != nil {
			return err
		}

		at := time.Now().UTC().Truncate(time.Microsecond)
		channel := point.SalesChannel
		channel.ReferenceVersion = "merchant-live-channel-revision"
		channel.ObservedAt = at
		expected = model.PointActivationEvidence{
			Master:                   master,
			MasterConsentCommandID:   masterConsent,
			MerchantReferenceVersion: 3, MerchantObservedAt: at,
			Channel: channel,
			SettlementDestination: model.SettlementDestinationReference{
				ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: at,
			},
		}
		expected.Plans = []model.PointActivationPlanEvidence{selectedPlan}
		return nil
	})
	require.NoError(t, err)

	activate := func(evidence model.PointActivationEvidence) error {
		return withTx(func(ctx context.Context, tx repo.Tx) error {
			pointsQ := store.Tx(tx)
			point, err := pointsQ.GetByID(ctx, owner.ID, pointID)
			if err != nil {
				return err
			}

			event, err := point.NewActivation(evidence, signer, uuid.New(), time.Now().UTC())
			if err != nil {
				return err
			}

			governed, decisionErr := pointfixture.WithDecision(ctx, tx, event)

			if decisionErr != nil {

				return decisionErr

			}

			return pointsQ.RecordTransition(ctx, governed)
		})
	}

	altered := expected
	altered.Plans = append([]model.PointActivationPlanEvidence(nil), expected.Plans...)
	altered.Plans[0].CurrentPurchaseLimits.MaxPurchaseAmountMinor++
	requireConstraint(t, activate(altered), "23514", "guard_merchant_acceptance_point_lifecycle")

	var additionalPlan model.FinancingPlanID
	var additionalVersion model.FinancingPlanVersionID
	err = f.admin.QueryRow(f.ctx, `
		WITH plan AS (
			INSERT INTO bnpl.financing_plans (code,name,credit_kind,status,current_version,created_at,updated_at)
			VALUES ('activation_second_plan','Second activation plan','pay_in_installments','active',1,now(),now()) RETURNING id
		)
		INSERT INTO bnpl.financing_plan_versions (plan_id,version,installment_count,initial_payment_required,schedule,created_by,created_at,published_by,published_at)
		SELECT plan.id,1,v.installment_count,v.initial_payment_required,v.schedule,gen_random_uuid(),now(),gen_random_uuid(),now()
		FROM plan CROSS JOIN bnpl.financing_plan_versions v WHERE v.id=$1 RETURNING plan_id,id`, planVersionID).Scan(&additionalPlan, &additionalVersion)
	require.NoError(t, err)
	addGrant := func(revision int, status string) error {
		_, err := f.runtime.Pool.Exec(f.ctx, `
			INSERT INTO merchant_point_eligibility_history (acceptance_point_id,merchant_profile_id,financing_plan_id,financing_plan_version_id,channel,revision,status,actor_subject_id,command_id,occurred_at,source)
			VALUES ($1,$2,$3,$4,'payment_link',$5,$6,$7,gen_random_uuid(),now(),'administrator')`, pointID, owner.ID, additionalPlan, additionalVersion, revision, status, signer)
		return err
	}
	require.NoError(t, addGrant(1, "approved"))
	require.NoError(t, activate(expected), "a separately approved but unsigned sibling cannot invalidate a complete plan")
	require.NoError(t, addGrant(2, "revoked"))

	var (
		persisted    model.PointActivationEvidence
		active       model.MerchantAcceptancePoint
		sibling      model.MerchantAcceptancePoint
		freshProfile model.MerchantProfile
	)
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		var err error
		persisted, err = store.ReadCurrentActivation(ctx, tx, scope)
		if err != nil {
			return err
		}

		pointsQ := store.Tx(tx)
		active, err = pointsQ.GetByID(ctx, owner.ID, pointID)
		if err != nil {
			return err
		}

		sibling, err = pointsQ.GetByID(ctx, owner.ID, siblingID)
		if err != nil {
			return err
		}

		profilesQ := merchantprofilerp.New().Tx(tx)
		freshProfile, err = profilesQ.GetByID(ctx, owner.ID)
		return err
	})
	require.NoError(t, err)
	require.Equal(t, expected.Plans, persisted.Plans)
	require.Equal(t, expected.Master, persisted.Master)
	require.Equal(t, expected.SettlementDestination, persisted.SettlementDestination)
	require.Equal(t, model.ActiveAcceptancePointStatus, active.Status)
	require.EqualValues(t, 1, active.LifecycleRevision)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, sibling.Status)
	require.Equal(t, model.PendingReviewMerchantStatus, freshProfile.Status)
	require.Empty(t, freshProfile.Currencies)

	// A grant and separately accepted Annex added after activation must not
	// rewrite the original Point evidence or require a new security revision.
	liveCount := func() int {
		var count int
		require.NoError(t, f.runtime.Pool.QueryRow(f.ctx,
			"SELECT count(*) FROM bnpl.point_live_plan_evidence($1,$2,now())", pointID, active.LifecycleRevision).Scan(&count))
		return count
	}
	require.Equal(t, 1, liveCount())
	links := merchantpaymentlinkrp.New()
	linkID, token := model.MerchantPaymentLinkID(uuid.New()), uuid.NewString()
	var publication model.PublishedMerchantPointPaymentLink
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		var err error
		publication, err = links.CreatePublishedPointRoot(ctx, tx, scope, active.LifecycleRevision, linkID, token, time.Now().UTC())
		return err
	})
	require.NoError(t, err)
	readLink := func() (model.PublishedMerchantPointPaymentLink, error) {
		var result model.PublishedMerchantPointPaymentLink
		err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			var err error
			result, err = links.GetPublishedPointLinkByToken(ctx, conn, token, time.Now().UTC())
			return err
		})
		return result, err
	}
	require.NoError(t, addGrant(3, "approved"))
	require.Equal(t, 1, liveCount(), "unsigned additional plan is not live")
	var nextAnnex model.AgreementID
	err = f.runtime.Pool.QueryRow(f.ctx, `
		INSERT INTO agreements (agreement_type,template_id,template_version,party_type,merchant_profile_id,
		  acceptance_point_id,master_agreement_id,status,party_snapshot,terms_snapshot,created_by)
		SELECT agreement_type,template_id,template_version,party_type,merchant_profile_id,
		  acceptance_point_id,master_agreement_id,'draft',party_snapshot,
		  jsonb_set(jsonb_set(jsonb_set(terms_snapshot,'{merchant_terms,0,plan_id}',to_jsonb($2::uuid)),
		    '{merchant_terms,0,plan_version_id}',to_jsonb($3::uuid)), '{point_approval_revision}','3'::jsonb),gen_random_uuid()
		FROM agreements WHERE id=$1 RETURNING id`, annex.ID, additionalPlan, additionalVersion).Scan(&nextAnnex)
	require.NoError(t, err)
	_, err = f.runtime.Pool.Exec(f.ctx, `
		UPDATE agreements SET status='pending_acceptance', updated_at=now(),
		  document_storage_key='agreements/'||id||'/issued.pdf',document_sha256=repeat('b',64)
		WHERE id=$1`, nextAnnex)
	require.NoError(t, err)
	require.Equal(t, 1, liveCount(), "issuance alone is not consent")
	_, err = f.runtime.Pool.Exec(f.ctx, `
		INSERT INTO merchant_onboarding_consents(command_id,agreement_id,merchant_profile_id,template_id,
		  template_version,document_sha256,actor_subject_id,actor_tenant_id,actor_context_id,acknowledged_at)
		SELECT gen_random_uuid(),id,merchant_profile_id,template_id,template_version,document_sha256,
		  $2,gen_random_uuid(),gen_random_uuid(),now() FROM agreements WHERE id=$1`, nextAnnex, signer)
	require.NoError(t, err)
	require.Equal(t, 1, liveCount(), "consent alone is not activation")
	_, err = f.runtime.Pool.Exec(f.ctx, `
		WITH d AS (
		  INSERT INTO decisions(type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,
		    jurisdiction,actor_type,actor_id,decided_at)
		  VALUES ('eligibility','agreement',$1,'approved',ARRAY['AGREEMENT_ACTIVATED'],'agreement','v1',
		    'IR','admin',gen_random_uuid(),now()) RETURNING id,decided_at
		)
		UPDATE agreements SET status='active',last_decision_id=d.id,governing_since=d.decided_at,updated_at=d.decided_at
		FROM d WHERE agreements.id=$1`, nextAnnex)
	require.NoError(t, err)
	require.Equal(t, 2, liveCount())
	resolved, err := readLink()
	require.NoError(t, err)
	require.Equal(t, publication.Link.ID, resolved.Link.ID, "the new plan is available on the original link")
	control := func(plan model.FinancingPlanID, revision int, blocked bool) {
		_, err := f.runtime.Pool.Exec(f.ctx, `
		INSERT INTO merchant_point_plan_controls(merchant_profile_id,acceptance_point_id,financing_plan_id,
		 revision,axis,blocked,actor_subject_id,actor_tenant_id,actor_context_id,reason,command_id,occurred_at)
		 VALUES ($1,$2,$3,$4,'merchant',$5,$6,gen_random_uuid(),gen_random_uuid(),'test plan pause',gen_random_uuid(),now())`, owner.ID, pointID, plan, revision, blocked, signer)
		require.NoError(t, err)
	}
	control(selectedPlan.PlanID, 1, true)
	require.Equal(t, 1, liveCount())
	resolved, err = readLink()
	require.NoError(t, err)
	require.Equal(t, linkID, resolved.Link.ID, "pausing the original plan does not invalidate the shared link")
	control(additionalPlan, 1, true)
	require.Zero(t, liveCount())
	_, err = readLink()
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.ErrorIs(t, err, model.ErrPointTermsNotCovered)
	control(additionalPlan, 2, false)
	resolved, err = readLink()
	require.NoError(t, err)
	require.Equal(t, linkID, resolved.Link.ID, "resuming a valid plan restores the same root without rotation")
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		current, err := store.ReadCurrentActivation(ctx, tx, scope)
		if err == nil {
			require.Equal(t, persisted, current, "new plan cannot rewrite immutable Point activation")
		}
		return err
	})
	require.NoError(t, err)

	var baseStatus model.MerchantAcceptancePointStatus
	err = f.runtime.Pool.QueryRow(f.ctx, "SELECT status FROM merchant_acceptance_points WHERE id = $1", pointID).Scan(&baseStatus)
	require.NoError(t, err)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, baseStatus, "the initial binding is never overwritten")

	wrongMerchant := scope
	wrongMerchant.ExternalMerchantID = model.ExternalMerchantID(uuid.New())
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := store.ReadCurrentActivation(ctx, tx, wrongMerchant)
		return err
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	_, err = f.admin.Exec(
		f.ctx,
		"UPDATE bnpl.merchant_acceptance_point_lifecycle SET activation_evidence = '{}' WHERE acceptance_point_id = $1",
		pointID,
	)
	requireConstraint(t, err, "23514", "guard_merchant_acceptance_point_lifecycle")

	suspend, err := active.NewTransition(model.SuspendedAcceptancePointStatus, signer, uuid.New(), time.Now().UTC())
	require.NoError(t, err)
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		pointsQ := store.Tx(tx)
		governed, decisionErr := pointfixture.WithDecision(ctx, tx, suspend)
		if decisionErr != nil {
			return decisionErr
		}
		return pointsQ.RecordTransition(ctx, governed)
	})
	require.NoError(t, err)

	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := store.ReadCurrentActivation(ctx, tx, scope)
		return err
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	require.Zero(t, liveCount(), "security suspension invalidates every live plan")

	var preserved int
	err = f.runtime.Pool.QueryRow(f.ctx, `
		SELECT count(*) FROM merchant_acceptance_point_lifecycle
		WHERE acceptance_point_id = $1 AND to_status = 'active' AND activation_evidence IS NOT NULL`, pointID,
	).Scan(&preserved)
	require.NoError(t, err)
	require.Equal(t, 1, preserved, "suspension does not remove historical activation evidence")
}

func insertPointActivationMaster(t *testing.T, f *securityFixture, owner model.MerchantProfile) model.AgreementID {
	t.Helper()

	draftID := insertMasterIssuanceDraft(t, f, owner, true)
	templateID := insertOnboardingAgreementTemplate(t, f, model.MerchantMasterAgreementType)
	transactionTime := time.Now().UTC().Truncate(time.Microsecond)
	command := uuid.New()
	params := repo.CreateAgreementParams{
		AgreementType: model.MerchantMasterAgreementType, TemplateID: templateID, TemplateVersion: 1,
		PartyType: model.MerchantAgreementPartyType, MerchantProfileID: &owner.ID, Status: model.DraftAgreementStatus,
		GuaranteedLimitCurrency: model.IRRCurrency, RequiredAcceptanceCount: 1,
		GenerationCommandID: &command, GenerationFingerprint: strings.Repeat("a", 64),
		PartySnapshot: individualMasterIssuanceParty(t, owner), TermsSnapshot: masterIssuanceTerms(t, draftID, 2),
		CreatedBy: model.SubjectID(uuid.New()), CreatedAt: transactionTime,
	}
	var id model.AgreementID
	err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			agreementsQ := agreementrp.New().Tx(tx)
			reserved, err := agreementsQ.Create(ctx, params)
			if err != nil {
				return err
			}

			id = reserved.ID
			_, err = agreementsQ.UpdateDocument(ctx, repo.UpdateAgreementDocumentParams{
				ID: id, DocumentStorageKey: "agreements/" + id.String() + "/issued.pdf",
				DocumentSHA256: strings.Repeat("a", 64), DocumentContentType: "application/pdf", UpdatedAt: transactionTime,
			})
			if err != nil {
				return err
			}

			_, err = agreementsQ.UpdateStatus(ctx, id, model.PendingAcceptanceAgreementStatus, nil, transactionTime)
			return err
		})
	})
	require.NoError(t, err)

	_, err = f.runtime.Pool.Exec(f.ctx, `
		INSERT INTO merchant_onboarding_consents (command_id, agreement_id, merchant_profile_id, template_id,
			template_version, document_sha256, actor_subject_id, actor_tenant_id, actor_context_id, acknowledged_at)
		SELECT gen_random_uuid(), id, merchant_profile_id, template_id, template_version, document_sha256,
			(party_snapshot #>> '{counterparty,merchant_legal,subject_id}')::uuid, gen_random_uuid(), gen_random_uuid(), now()
		FROM agreements WHERE id = $1`, id)
	require.NoError(t, err)

	return id
}

func insertActivationPointPolicy(
	t *testing.T,
	f *securityFixture,
	point model.MerchantAcceptancePointID,
	family string,
	at time.Time,
) model.AgreementPolicyRef {
	t.Helper()

	id := uuid.New()
	configuration := "{}"
	switch family {
	case "merchant_commission":
		configuration = `{"default_rate_bps":0,"channel_rates":{"payment_link":0},"currency":"IRR"}`

	case "merchant_settlement":
		configuration = `{"installments":[{"month_offset":1,"day_of_month":10,"share_bps":10000}],"business_day_adjustment":"none"}`

	case "merchant_provisioning":
		configuration = `{"max_amount_minor":1000000000,"max_tenure_months":12,"enable_installments":true,"enable_monthly":false}`
	}

	_, err := f.runtime.Exec(
		f.ctx,
		`WITH p AS (
			INSERT INTO bnpl.policies (id,family,code,name,created_by,created_at)
			VALUES ($1,$2,'activation_fixture','Point activation fixture',$3,$4) RETURNING id,family
		), v AS (
			INSERT INTO bnpl.policy_versions
				(id,policy_id,version,revision,schema_version,evaluator_version,configuration,
				 created_by,created_at,updated_by,updated_at,published_by,published_at)
			SELECT gen_random_uuid(),p.id,1,1,1,'v1',$6::jsonb,$3,$4,$3,$4,$3,$4 FROM p RETURNING id,policy_id
		)
		INSERT INTO bnpl.policy_assignments
			(managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,
			 valid_from,created_by,created_at,updated_at)
		SELECT v.id,p.family,v.policy_id::text,'1',
			CASE WHEN p.family='merchant_provisioning' THEN 'global' ELSE 'merchant_acceptance_point' END,
			CASE WHEN p.family='merchant_provisioning' THEN '*' ELSE $5 END,$4,$3::uuid::text,$4,$4
		FROM v JOIN p ON p.id=v.policy_id`,
		id,
		family,
		uuid.New(),
		at,
		point.String(),
		configuration,
	)
	require.NoError(t, err)

	return model.AgreementPolicyRef{ID: id.String(), Version: "1"}
}

func fixtureActivationPlan(t *testing.T, f *securityFixture, point model.MerchantAcceptancePointID, proof model.PointActivationPlanEvidence, at time.Time) model.PointActivationPlanEvidence {
	t.Helper()

	var selection model.PointActivationPlanSelection
	var raw []byte
	err := f.runtime.Pool.QueryRow(f.ctx, `
		SELECT (terms_snapshot #>> '{merchant_terms,0,plan_id}')::uuid,
		    (terms_snapshot #>> '{merchant_terms,0,plan_version_id}')::uuid,
		    terms_snapshot #> '{merchant_terms,0,point_purchase_limits}'
		FROM agreements WHERE id=$1`, proof.Annex.ID).Scan(&selection.PlanID, &selection.PlanVersionID, &raw)
	require.NoError(t, err)

	var accepted model.PointPurchaseLimits
	require.NoError(t, json.Unmarshal(raw, &accepted))
	current := accepted
	current.ProvisioningPolicy = insertActivationPointPolicy(t, f, point, "merchant_provisioning", at)

	return model.PointActivationPlanEvidence{
		PointActivationPlanSelection: selection,
		Annex:                        proof.Annex, AnnexConsentCommandID: proof.AnnexConsentCommandID,
		ApprovalRevision: proof.ApprovalRevision, CommissionPolicy: proof.CommissionPolicy, SettlementPolicy: proof.SettlementPolicy,
		AcceptedPurchaseLimits: accepted, CurrentPurchaseLimits: current,
	}
}
