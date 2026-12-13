//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestRuntimeMerchantCommercialTermsAreOneTimeAndEvidenceBound(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	r := merchantprofilerp.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	merchant := model.ExternalMerchantID(uuid.New())
	subject := model.ExternalSubjectID(uuid.New())
	terms := model.MerchantCommercialTerms{
		FundingModels:    []model.FundingModel{model.PlatformFundedFundingModel},
		SettlementModels: []model.SettlementModel{model.DirectSettlementModel},
		Currencies:       []model.Currency{model.IRRCurrency},
		RiskTier:         model.MediumRiskTier,
		MaxAmountMinor:   47500000,
		Currency:         model.IRRCurrency,
		MaxTenureMonths:  12,
	}

	_, err := f.runtime.Exec(f.ctx, `
INSERT INTO bnpl.merchant_profiles (external_merchant_id, display_name, status, risk_tier, max_tenure_months, jurisdiction)
VALUES ($1, 'bypass', 'active', 'low', 12, 'IR')`, merchant)
	requireCommercialTermsCheckViolation(t, err)

	var profile model.MerchantProfile
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := r.Tx(tx)
			created, err := q.Create(
				ctx,
				merchant,
				"projection",
				model.PendingReviewMerchantStatus,
				[]model.FundingModel{},
				[]model.SettlementModel{},
				[]model.Currency{},
				model.HighRiskTier,
				0,
				"",
				0,
				model.IRJurisdiction,
				now,
				now,
			)
			if err != nil {
				return err
			}

			profile = created

			return nil
		})
	})
	require.NoError(t, err)

	issue := func(ctx context.Context, in model.MerchantCommercialTerms, approvalID model.DecisionID, abort bool) (model.MerchantProfile, error) {
		var issued model.MerchantProfile
		err := f.runtime.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := r.Tx(tx)
				_, err := q.LockByID(ctx, profile.ID)
				if err != nil {
					return err
				}

				issued, err = r.ProvisionInitialCommercialTerms(
					ctx,
					tx,
					profile.ID,
					approvalID,
					in,
					now,
				)
				if err != nil {
					return err
				}

				if abort {
					return context.Canceled
				}

				return nil
			})
		})

		return issued, err
	}

	checkerID, sameActorID, wrongAgreementID := seedCommercialTermsDecisions(t, f, profile.ID, terms, now)
	_, err = issue(f.ctx, terms, checkerID, false)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	// Existing lifecycle and Merchant Reference projection stay independent.
	_, err = f.runtime.Exec(
		f.ctx,
		`UPDATE bnpl.merchant_profiles SET status = 'active', commercial_status = 'ACTIVE',
        external_subject_id = $2, aggregate_version = 7 WHERE id = $1`,
		profile.ID,
		subject,
	)
	require.NoError(t, err)

	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.merchant_profiles SET max_amount_minor = 1 WHERE id = $1`, profile.ID)
	requireCommercialTermsCheckViolation(t, err)
	_, err = issue(f.ctx, terms, model.DecisionID(uuid.New()), false)
	requireCommercialTermsCheckViolation(t, err)
	_, err = issue(f.ctx, terms, sameActorID, false)
	requireCommercialTermsCheckViolation(t, err)
	_, err = issue(f.ctx, terms, wrongAgreementID, false)
	requireCommercialTermsCheckViolation(t, err)

	wrongEvidence := terms
	wrongEvidence.MaxAmountMinor++
	_, err = issue(f.ctx, wrongEvidence, checkerID, false)
	requireCommercialTermsCheckViolation(t, err)

	duplicateCurrencies := terms
	duplicateCurrencies.Currencies = []model.Currency{model.IRRCurrency, model.IRRCurrency}
	_, err = issue(f.ctx, duplicateCurrencies, checkerID, false)
	requireCommercialTermsCheckViolation(t, err)

	_, err = issue(f.ctx, terms, checkerID, true)
	require.ErrorIs(t, err, context.Canceled)
	var marker *model.DecisionID
	var limit uint64
	err = f.runtime.QueryRow(f.ctx, `SELECT commercial_terms_approval_id, max_amount_minor FROM bnpl.merchant_profiles WHERE id = $1`, profile.ID).Scan(&marker, &limit)
	require.NoError(t, err)
	require.Nil(t, marker)
	require.Zero(t, limit)

	type result struct {
		p   model.MerchantProfile
		err error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			p, err := issue(f.ctx, terms, checkerID, false)
			results <- result{p: p, err: err}
		}()
	}
	close(start)

	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}

	require.NoError(t, a.err)
	require.True(t, cerr.IsCode(b.err, cerr.CodeConflict), "%v", b.err)
	require.Equal(t, terms.FundingModels, a.p.FundingModels)
	require.Equal(t, terms.SettlementModels, a.p.SettlementModels)
	require.Equal(t, terms.Currencies, a.p.Currencies)
	require.Equal(t, terms.MaxAmountMinor, a.p.MaxAmountMinor)
	require.Equal(t, terms.Currency, a.p.Currency)
	require.Equal(t, terms.MaxTenureMonths, a.p.MaxTenureMonths)
	require.Equal(t, terms.RiskTier, a.p.RiskTier)
	require.Equal(t, model.ActiveMerchantStatus, a.p.Status)
	require.Equal(t, model.ActiveMerchantCommercialStatus, a.p.CommercialStatus)
	require.Equal(t, &subject, a.p.ExternalSubjectID)
	require.EqualValues(t, 7, a.p.AggregateVersion)

	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.merchant_profiles SET commercial_terms_approval_id = NULL WHERE id = $1`, profile.ID)
	requireCommercialTermsCheckViolation(t, err)
	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.merchant_profiles SET max_amount_minor = max_amount_minor + 1 WHERE id = $1`, profile.ID)
	requireCommercialTermsCheckViolation(t, err)
	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.merchant_profiles SET status = 'suspended' WHERE id = $1`, profile.ID)
	require.NoError(t, err)

	err = f.runtime.QueryRow(f.ctx, `SELECT commercial_terms_approval_id, max_amount_minor FROM bnpl.merchant_profiles WHERE id = $1`, profile.ID).Scan(&marker, &limit)
	require.NoError(t, err)
	require.Equal(t, &checkerID, marker)
	require.Equal(t, terms.MaxAmountMinor, limit)
}

func seedCommercialTermsDecisions(
	t *testing.T,
	f *securityFixture,
	profileID model.MerchantProfileID,
	terms model.MerchantCommercialTerms,
	at time.Time,
) (model.DecisionID, model.DecisionID, model.DecisionID) {
	t.Helper()
	makerActorID, checkerActorID := uuid.New(), uuid.New()
	makerID, checkerID, sameActorID := model.DecisionID(uuid.New()), model.DecisionID(uuid.New()), model.DecisionID(uuid.New())
	wrongAgreementID := model.DecisionID(uuid.New())
	agreementID, versionID, tenantID, contextID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	type actorEvidence struct {
		Subject uuid.UUID `json:"subject_id"`
		Tenant  uuid.UUID `json:"tenant_id"`
		Context uuid.UUID `json:"context_id"`
	}

	const insertDecision = `
INSERT INTO bnpl.decisions(id, type, target_type, target_id, outcome, reason_codes, policy_id, policy_version,
    jurisdiction, actor_type, actor_id, prior_decision_id, decided_at)
VALUES ($1, 'policy_governance', 'merchant_profile', $2, $3, ARRAY[$4]::text[], 'merchant_commercial_terms',
    'v1', 'IR', 'admin', $5, $6, $7)`
	const insertReason = `
INSERT INTO bnpl.decision_reasons(decision_id, sequence_no, reason_code, rule_code, rule_version, evaluation_outcome, evidence, created_at)
VALUES ($1, 1, $2, 'merchant_commercial_terms', 'v1', 'passed', $3, $4)`
	write := func(id model.DecisionID, outcome, reason string, actor uuid.UUID, prior *model.DecisionID) {
		t.Helper()
		agreement := agreementID
		if id == wrongAgreementID {
			agreement = uuid.New()
		}

		evidence, err := json.Marshal(struct {
			Terms model.MerchantCommercialTerms `json:"terms"`
			actorEvidence
			MerchantProfileID model.MerchantProfileID `json:"merchant_profile_id"`
			AgreementID       uuid.UUID               `json:"agreement_id"`
			PlanVersionID     uuid.UUID               `json:"financing_plan_version_id"`
			PurchaseChannel   model.PurchaseChannel   `json:"purchase_channel"`
			ProposalID        *model.DecisionID       `json:"proposal_id,omitempty"`
			Maker             actorEvidence           `json:"maker"`
			Qualification     map[string]string       `json:"qualification"`
		}{
			Terms: terms, actorEvidence: actorEvidence{actor, tenantID, contextID}, MerchantProfileID: profileID,
			AgreementID: agreement, PlanVersionID: versionID, PurchaseChannel: model.OnlinePurchaseChannel,
			ProposalID: prior, Maker: actorEvidence{makerActorID, tenantID, contextID},
			Qualification: map[string]string{"checkout_policy_id": "test"},
		})
		require.NoError(t, err)
		_, err = f.runtime.Exec(
			f.ctx,
			insertDecision,
			id,
			profileID,
			outcome,
			reason,
			actor,
			prior,
			at,
		)
		require.NoError(t, err)
		_, err = f.runtime.Exec(
			f.ctx,
			insertReason,
			id,
			reason,
			evidence,
			at,
		)
		require.NoError(t, err)
	}
	write(
		makerID,
		"conditional",
		"MERCHANT_COMMERCIAL_TERMS_PROPOSED",
		makerActorID,
		nil,
	)
	write(
		checkerID,
		"approved",
		"MERCHANT_COMMERCIAL_TERMS_APPROVED",
		checkerActorID,
		&makerID,
	)
	write(
		sameActorID,
		"approved",
		"MERCHANT_COMMERCIAL_TERMS_APPROVED",
		makerActorID,
		&makerID,
	)

	write(
		wrongAgreementID,
		"approved",
		"MERCHANT_COMMERCIAL_TERMS_APPROVED",
		checkerActorID,
		&makerID,
	)

	return checkerID, sameActorID, wrongAgreementID
}

func requireCommercialTermsCheckViolation(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "%v", err)
	require.Equal(t, pgerrcode.CheckViolation, pgErr.Code)
}
