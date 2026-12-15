//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
)

const customerCreditLimitsPath = "/api/v1/customer-credit/initiate?credit_kind=pay_in_installments"

// An explicit fixture allocation grants this amount; the managed policy owns
// its validity and the maximum. This fixture does not enable public allocation.
const (
	staticInitialLimitAmountMinor = 90_000_000
	staticInitialLimitCurrency    = "IRR"
	staticInitialLimitValidFor    = 365 * 24 * time.Hour
	staticInitialLimitPolicyID    = "f1acc8a7-e7d3-4ca0-871c-506fc6fe11e1"
	staticInitialLimitReason      = "FIXED_CREDIT_ALLOCATION_APPROVED"
	staticInitialLimitVersion     = "1"
)

// -----------------------------------------------------------------------------
// Response DTOs
// -----------------------------------------------------------------------------

type creditLimitDTO struct {
	AmountMinor   uint64     `json:"amount_minor"`
	Currency      string     `json:"currency"`
	Status        string     `json:"status"`
	EffectiveFrom time.Time  `json:"effective_from"`
	ExpiresAt     *time.Time `json:"expires_at"`
}

type creditLimitDecisionDTO struct {
	Outcome     string   `json:"outcome"`
	ReasonCodes []string `json:"reason_codes"`
}

type assignInitialLimitDataDTO struct {
	Result              string                      `json:"result"`
	CreditLimitDecision creditLimitDecisionDTO      `json:"credit_limit_decision"`
	CreditLimit         *creditLimitDTO             `json:"credit_limit"`
	CreditRequest       *model.CreditRequestSummary `json:"credit_request"`
}

// -----------------------------------------------------------------------------
// Request construction and auth headers
// -----------------------------------------------------------------------------

// assignInitialLimit POSTs with no body. The customer is resolved from
// the trusted subject via the local CRS fixture.
func assignInitialLimit(t *testing.T, headers map[string]string) *http.Response {
	t.Helper()
	return doRequest(
		t,
		http.MethodPost,
		customerCreditLimitsPath,
		headers,
		nil,
	)
}

// -----------------------------------------------------------------------------
// Customer setup
// -----------------------------------------------------------------------------

// activeCustomerProfile is a profile inserted directly into the database, ready
// for initial credit assignment. MobileE164, the legal person's national code,
// and ExternalCustomerID match the loopback CRS fixture.
type activeCustomerProfile struct {
	SubjectID          model.SubjectID
	ExternalCustomerID model.ExternalCustomerID
	CustomerID         model.CustomerID
}

func createActiveCustomerProfile(t *testing.T) activeCustomerProfile {
	t.Helper()

	// Unique E.164 so concurrent tests do not collide on noop CRS ids.
	mobile := fmt.Sprintf("+9891%08d", time.Now().UnixNano()%100_000_000)
	externalCustomerID, err := model.ParseExternalCustomerID(
		uuid.NewSHA1(fixtureCustomerNamespace, []byte(mobile)).String(),
	)
	require.NoError(t, err)

	customerID := insertCustomerProfile(t, externalCustomerID, model.ActiveCustomerStatus)
	seedCreditLimitForCustomer(t, externalCustomerID)

	subject := model.SubjectID(externalSubjectIDForCustomer(t, customerID))
	storeCreditFixtureSubject(subject, externalCustomerID, fixtureNationalCode(externalCustomerID))
	t.Cleanup(func() { creditFixtureSubjects.Delete(subject.String()) })

	return activeCustomerProfile{
		SubjectID:          subject,
		ExternalCustomerID: externalCustomerID,
		CustomerID:         customerID,
	}
}

func creditHeadersFor(bp activeCustomerProfile) map[string]string {
	return creditCreateAuthHeaders(bp.SubjectID)
}

// newMissingProfileAuth returns headers for a mobile that has no local profile yet.
// externalCustomerID is the fixture CRS id that AssignInitialLimit will bind.
func newMissingProfileAuth(t *testing.T) (map[string]string, model.ExternalCustomerID) {
	t.Helper()

	mobile := fmt.Sprintf("+9892%08d", time.Now().UnixNano()%100_000_000)
	externalCustomerID, err := model.ParseExternalCustomerID(
		uuid.NewSHA1(fixtureCustomerNamespace, []byte(mobile)).String(),
	)
	require.NoError(t, err)

	seedCreditLimitForCustomer(t, externalCustomerID)

	subject := model.SubjectID(uuid.New())
	storeCreditFixtureSubject(subject, externalCustomerID, fixtureNationalCode(externalCustomerID))
	t.Cleanup(func() { creditFixtureSubjects.Delete(subject.String()) })

	headers := creditCreateAuthHeaders(subject)
	return headers, externalCustomerID
}

// seedCreditLimitForCustomer uses a real published evaluator and explicit
// individual allocation for this synthetic profile. The public rule remains
// disabled. BNPL still decides, verifies the CRS identity and records evidence.
func seedCreditLimitForCustomer(t *testing.T, id model.ExternalCustomerID) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tx, err := testDB.Begin(ctx)
	require.NoError(t, err)
	defer func() {
		if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("rollback E2E fixture transaction: %v", err)
		}
	}()

	_, err = tx.Exec(
		ctx,
		`
WITH p AS (
  INSERT INTO bnpl.policies(id,family,code,name,created_by,created_at)
  VALUES($1,$2,'e2e_credit_limit','E2E managed credit limit',$3,now())
  ON CONFLICT (id) DO NOTHING RETURNING id,created_by
), v AS (
  INSERT INTO bnpl.policy_versions(id,policy_id,version,revision,schema_version,evaluator_version,configuration,
                                   created_by,created_at,updated_at,updated_by,published_at,published_by)
  SELECT id,id,1,2,1,'v1','{"default_amount_minor":90000000,"max_amount_minor":2000000000,"valid_days":365}'::jsonb,
         created_by,now(),now(),created_by,now(),created_by FROM p RETURNING id,created_by
), a AS (
  INSERT INTO bnpl.policy_assignments(managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,
                                     valid_from,created_by,created_at,updated_at)
  SELECT id,$2,id::text,'1','global','*',now(),created_by::text,now(),now() FROM v RETURNING policy_family
)
INSERT INTO bnpl.policy_family_revisions(family,revision)
SELECT policy_family,1 FROM a
ON CONFLICT(family) DO UPDATE SET revision=policy_family_revisions.revision+1`,
		staticInitialLimitPolicyID,
		initialcreditlimit.FamilyCode,
		uuid.New(),
	)
	require.NoError(t, err)

	_, err = tx.Exec(
		ctx,
		`
INSERT INTO bnpl.credit_allocation_rules(scope,credit_kind,currency,strategy,version,created_by,created_at)
VALUES ('default','pay_in_installments','IRR','disabled',1,'e2e',now()),
       ('default','pay_next_month','IRR','disabled',1,'e2e',now())
ON CONFLICT DO NOTHING`,
	)
	require.NoError(t, err)

	_, err = tx.Exec(
		ctx,
		`
WITH e AS (
  INSERT INTO bnpl.credit_eligibility_entries(national_code,created_by,created_at)
  VALUES($1,'e2e',now()) RETURNING id
)
INSERT INTO bnpl.credit_allocation_rules(scope,eligibility_id,credit_kind,currency,strategy,fixed_amount_minor,version,created_by,created_at)
SELECT 'individual',id,'pay_in_installments','IRR','fixed_limit',$2,1,'e2e',now() FROM e`,
		fixtureNationalCode(id),
		staticInitialLimitAmountMinor,
	)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
}

// -----------------------------------------------------------------------------
// Direct database access
// -----------------------------------------------------------------------------

type creditAccountRow struct {
	ID                  uuid.UUID
	CustomerID          model.CustomerID
	LastLimitDecisionID model.DecisionID
	AmountMinor         uint64
	ExposureAmountMinor uint64
	Currency            string
	Status              string
	EffectiveFrom       time.Time
	ExpiresAt           *time.Time
	RevokedAt           *time.Time
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type creditTransactionRow struct {
	ID              uuid.UUID
	CreditAccountID uuid.UUID
	Type            string
	AmountMinor     uint64
	Currency        string
	ReasonCode      string
	ReferenceType   string
	ReferenceID     uuid.UUID
}

func queryCreditAccountsByCustomerID(t *testing.T, customerID model.CustomerID) []creditAccountRow {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := testDB.Query(ctx, `
		SELECT id, customer_id, last_limit_decision_id, limit_amount_minor, exposure_amount_minor, currency,
		       status, effective_from, expires_at, revoked_at, created_at, updated_at
		FROM bnpl.credit_accounts
		WHERE customer_id = $1
		ORDER BY created_at ASC, id ASC
	`, customerID)
	require.NoError(t, err)
	defer rows.Close()

	results := make([]creditAccountRow, 0)
	for rows.Next() {
		var idStr, customerIDStr, decisionIDStr string
		var r creditAccountRow

		require.NoError(t, rows.Scan(
			&idStr,
			&customerIDStr,
			&decisionIDStr,
			&r.AmountMinor,
			&r.ExposureAmountMinor,
			&r.Currency,
			&r.Status,
			&r.EffectiveFrom,
			&r.ExpiresAt,
			&r.RevokedAt,
			&r.CreatedAt,
			&r.UpdatedAt,
		))

		r.ID = assertValidUUID(t, idStr)
		r.CustomerID = model.CustomerID(assertValidUUID(t, customerIDStr))
		r.LastLimitDecisionID = model.DecisionID(assertValidUUID(t, decisionIDStr))
		results = append(results, r)
	}
	require.NoError(t, rows.Err())

	return results
}

func queryCreditTransactionsByAccountID(t *testing.T, accountID uuid.UUID) []creditTransactionRow {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := testDB.Query(ctx, `
		SELECT id, credit_account_id, type, amount_minor, currency, reason_code, reference_type, reference_id
		FROM bnpl.credit_transactions
		WHERE credit_account_id = $1
		ORDER BY occurred_at ASC, id ASC
	`, accountID)
	require.NoError(t, err)
	defer rows.Close()

	results := make([]creditTransactionRow, 0)
	for rows.Next() {
		var idStr, accountIDStr, referenceIDStr string
		var r creditTransactionRow
		require.NoError(t, rows.Scan(
			&idStr,
			&accountIDStr,
			&r.Type,
			&r.AmountMinor,
			&r.Currency,
			&r.ReasonCode,
			&r.ReferenceType,
			&referenceIDStr,
		))
		r.ID = assertValidUUID(t, idStr)
		r.CreditAccountID = assertValidUUID(t, accountIDStr)
		r.ReferenceID = assertValidUUID(t, referenceIDStr)
		results = append(results, r)
	}
	require.NoError(t, rows.Err())

	return results
}

func countAllCreditAccounts(t *testing.T) int {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var count int
	require.NoError(t, testDB.QueryRow(ctx, `SELECT count(*) FROM bnpl.credit_accounts`).Scan(&count))

	return count
}

func countActiveCreditAccountsByCustomerID(t *testing.T, customerID model.CustomerID) int {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var count int
	require.NoError(t, testDB.QueryRow(
		ctx,
		`SELECT count(*) FROM bnpl.credit_accounts WHERE customer_id = $1 AND status = 'active'`,
		customerID,
	).Scan(&count))

	return count
}

func countDecisionsByTargetAndType(t *testing.T, targetType string, targetID uuid.UUID, decisionType string) int {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var count int
	require.NoError(t, testDB.QueryRow(
		ctx,
		`SELECT count(*) FROM bnpl.decisions WHERE target_type = $1 AND target_id = $2 AND type = $3`,
		targetType,
		targetID,
		decisionType,
	).Scan(&count))

	return count
}

// expireCreditAccount forces expires_at on an existing credit account into the past
// and marks it expired so a refresh path is eligible.
func expireCreditAccount(t *testing.T, creditAccountID uuid.UUID, expiresAt time.Time) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := testDB.Exec(ctx, `
		UPDATE bnpl.credit_accounts
		SET expires_at = $2, status = 'expired', updated_at = now()
		WHERE id = $1
	`, creditAccountID, expiresAt)
	require.NoError(t, err)
}

// setCustomerProfileStatus forces a customer profile's lifecycle status.
func setCustomerProfileStatus(t *testing.T, customerID model.CustomerID, status model.CustomerStatus) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := testDB.Exec(ctx, `
		UPDATE bnpl.customer_profiles
		SET status = $2, updated_at = now()
		WHERE id = $1
	`, customerID, string(status))
	require.NoError(t, err)
}

// -----------------------------------------------------------------------------
// 1. Successful initial credit limit assignment
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_Create_Succeeds(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)

	response := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusCreated, response.StatusCode)

	data, meta := decodeSuccess[assignInitialLimitDataDTO](t, response)

	assert.Equal(t, "CUSTOMER_INITIAL_CREDIT_LIMIT_ASSIGNED", meta.Code)
	assert.Equal(t, http.StatusCreated, meta.StatusCode)
	assert.NotEmpty(t, meta.TraceID)
	assert.NotEmpty(t, meta.RequestID)

	assert.Equal(t, "created", data.Result)

	decision := data.CreditLimitDecision
	assert.Equal(t, "limit_set", decision.Outcome)
	assert.Contains(t, decision.ReasonCodes, staticInitialLimitReason)

	require.NotNil(t, data.CreditLimit)
	assert.Equal(t, uint64(staticInitialLimitAmountMinor), data.CreditLimit.AmountMinor)
	assert.Equal(t, staticInitialLimitCurrency, data.CreditLimit.Currency)
	assert.Equal(t, "active", data.CreditLimit.Status)
	assertNonZeroTime(t, data.CreditLimit.EffectiveFrom)
	require.NotNil(t, data.CreditLimit.ExpiresAt)
	assert.True(t, data.CreditLimit.ExpiresAt.After(data.CreditLimit.EffectiveFrom))

	assertTraceHeadersGenerated(t, response.Header)

	rows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, rows, 1, "exactly one credit account row must be persisted")
	row := rows[0]
	accountID := row.ID
	decisionID := row.LastLimitDecisionID
	assert.Equal(t, uint64(staticInitialLimitAmountMinor), row.AmountMinor)
	assert.Equal(t, uint64(0), row.ExposureAmountMinor)
	assert.Equal(t, staticInitialLimitCurrency, row.Currency)
	assert.Equal(t, "active", row.Status)
	require.NotNil(t, row.ExpiresAt)
	assert.True(t, row.ExpiresAt.After(row.EffectiveFrom))
	assert.Nil(t, row.RevokedAt)

	persistedDecision := queryDecisionByID(t, decisionID)
	assert.Equal(t, "credit_limit", persistedDecision.Type)
	assert.Equal(t, "limit_set", persistedDecision.Outcome)
	assert.Equal(t, bp.CustomerID.UUID(), persistedDecision.TargetID)
	assert.Equal(t, staticInitialLimitPolicyID, persistedDecision.PolicyID)
	assert.Equal(t, staticInitialLimitVersion, persistedDecision.PolicyVersion)
	assert.Contains(t, persistedDecision.ReasonCodes, staticInitialLimitReason)

	profile, found := queryCustomerProfile(t, bp.ExternalCustomerID)
	require.True(t, found)
	assert.Equal(t, "active", profile.Status)

	txs := queryCreditTransactionsByAccountID(t, accountID)
	require.Len(t, txs, 1)
	assert.Equal(t, "limit_set", txs[0].Type)
	assert.Equal(t, uint64(staticInitialLimitAmountMinor), txs[0].AmountMinor)
	assert.Equal(t, "decision", txs[0].ReferenceType)
	assert.Equal(t, decisionID.UUID(), txs[0].ReferenceID)

	assert.Equal(t, 1, countAllCreditAccounts(t))
	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID))
	assert.Equal(t, 1, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"))
}

// -----------------------------------------------------------------------------
// 2. Missing profile is auto-created
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_MissingProfile_IsCreatedAndAssigned(t *testing.T) {
	resetDatabase(t)

	headers, externalCustomerID := newMissingProfileAuth(t)
	require.Equal(t, 0, countAllCustomerProfiles(t))

	response := assignInitialLimit(t, headers)
	require.Equal(t, http.StatusCreated, response.StatusCode)

	data, _ := decodeSuccess[assignInitialLimitDataDTO](t, response)
	assert.Equal(t, "created", data.Result)
	require.NotNil(t, data.CreditLimit)
	assert.Equal(t, uint64(staticInitialLimitAmountMinor), data.CreditLimit.AmountMinor)
	assert.Equal(t, staticInitialLimitCurrency, data.CreditLimit.Currency)
	assert.Equal(t, "active", data.CreditLimit.Status)
	assert.Equal(t, "limit_set", data.CreditLimitDecision.Outcome)

	profile, found := queryCustomerProfile(t, externalCustomerID)
	require.True(t, found, "missing profile must be created")
	assert.NotEqual(t, uuid.Nil, profile.ID)
	assert.Equal(t, externalCustomerID, profile.ExternalCustomerID)
	assert.Equal(t, "active", profile.Status)
	assert.Equal(t, "IR", profile.Jurisdiction)

	assert.Equal(t, 1, countAllCustomerProfiles(t))
	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, model.CustomerID(profile.ID)))
}

func TestE2E_CustomerCreditLimit_MissingProfile_ConcurrentRequests_CreateOneProfile(t *testing.T) {
	resetDatabase(t)

	headers, externalCustomerID := newMissingProfileAuth(t)

	const concurrency = 8

	var wg sync.WaitGroup
	statusCodes := make([]int, concurrency)
	responseBodies := make([][]byte, concurrency)
	requestErrs := make([]error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			request, reqErr := http.NewRequest(http.MethodPost, e2eBaseURL+customerCreditLimitsPath, nil)
			if reqErr != nil {
				requestErrs[idx] = reqErr
				return
			}

			for name, value := range headers {
				request.Header.Set(name, value)
			}

			response, doErr := e2eClient.Do(request)
			if doErr != nil {
				requestErrs[idx] = doErr
				return
			}

			raw, readErr := readAndClose(response)
			if readErr != nil {
				requestErrs[idx] = readErr
				return
			}

			statusCodes[idx] = response.StatusCode
			responseBodies[idx] = raw
		}(i)
	}
	wg.Wait()

	for i, err := range requestErrs {
		require.NoErrorf(t, err, "concurrent request %d failed", i)
	}

	requestID := assertConcurrentCreditResponses(t, statusCodes, responseBodies)

	assert.Equal(t, 1, countAllCustomerProfiles(t), "exactly one customer profile must be created")
	assert.Equal(t, 1, countAllCreditAccounts(t))

	profile, found := queryCustomerProfile(t, externalCustomerID)
	require.True(t, found)
	assert.NotEqual(t, uuid.Nil, profile.ID)
	assert.Equal(t, externalCustomerID, profile.ExternalCustomerID)
	assert.Equal(t, "active", profile.Status)
	assert.Equal(t, "IR", profile.Jurisdiction)
	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, model.CustomerID(profile.ID)))
	customerID := model.CustomerID(profile.ID)
	rows := queryCreditAccountsByCustomerID(t, customerID)
	require.Len(t, rows, 1)
	assertCreditRequestGrant(
		t,
		requestID,
		customerID,
		rows[0],
		1,
	)
}

func TestE2E_CustomerCreditLimit_DistinctSubjectsShareOneCreditOwner(t *testing.T) {
	resetDatabase(t)

	first, firstCustomer := newMissingProfileAuth(t)
	secondSubject := model.SubjectID(uuid.New())
	secondCustomer := model.ExternalCustomerID(uuid.New())
	storeCreditFixtureSubject(secondSubject, secondCustomer, fixtureNationalCode(firstCustomer))
	t.Cleanup(func() { creditFixtureSubjects.Delete(secondSubject.String()) })

	second := creditCreateAuthHeaders(secondSubject)
	type result struct {
		status int
		err    error
	}

	pending := make(chan result, 2)
	for _, headers := range []map[string]string{first, second} {
		go func(headers map[string]string) {
			req, err := http.NewRequest(http.MethodPost, e2eBaseURL+customerCreditLimitsPath, nil)
			if err != nil {
				pending <- result{err: err}
				return
			}

			for name, value := range headers {
				req.Header.Set(name, value)
			}

			resp, err := e2eClient.Do(req)
			if err != nil {
				pending <- result{err: err}
				return
			}

			_, err = readAndClose(resp)
			pending <- result{status: resp.StatusCode, err: err}
		}(headers)
	}

	for range 2 {
		res := <-pending
		require.NoError(t, res.err)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated, http.StatusAccepted}, res.status)
	}

	ctx := t.Context()
	var customers, owners int
	err := testDB.QueryRow(ctx, `
		SELECT count(*), count(DISTINCT credit_owner_id)
		FROM bnpl.customer_profiles WHERE external_customer_id IN ($1, $2)
	`, firstCustomer, secondCustomer).Scan(&customers, &owners)
	require.NoError(t, err)
	require.Equal(t, 2, customers)
	require.Equal(t, 1, owners)
	require.Equal(t, 1, countAllCreditAccounts(t))
}

func TestE2E_CustomerCreditLimit_MissingProfile_IdempotentRetry(t *testing.T) {
	resetDatabase(t)

	headers, externalCustomerID := newMissingProfileAuth(t)

	first := assignInitialLimit(t, headers)
	require.Equal(t, http.StatusCreated, first.StatusCode)
	firstData, _ := decodeSuccess[assignInitialLimitDataDTO](t, first)
	assert.Equal(t, "created", firstData.Result)

	second := assignInitialLimit(t, headers)
	require.Equal(t, http.StatusOK, second.StatusCode)
	secondData, _ := decodeSuccess[assignInitialLimitDataDTO](t, second)
	assert.Equal(t, "already_assigned", secondData.Result)

	profile, found := queryCustomerProfile(t, externalCustomerID)
	require.True(t, found)

	assert.Equal(t, 1, countAllCustomerProfiles(t))
	assert.Equal(t, 1, countAllCreditAccounts(t))
	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, model.CustomerID(profile.ID)))
}

// -----------------------------------------------------------------------------
// 3. Customer profile status restrictions
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_NonActiveProfile_IsDenied(t *testing.T) {
	tests := []struct {
		name   string
		status model.CustomerStatus
	}{
		{"deactivated", model.DeactivatedCustomerStatus},
		{"terminated", model.TerminatedCustomerStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetDatabase(t)

			bp := createActiveCustomerProfile(t)
			setCustomerProfileStatus(t, bp.CustomerID, tt.status)

			response := assignInitialLimit(t, creditHeadersFor(bp))
			require.Equal(t, http.StatusConflict, response.StatusCode)
			assert.Equal(t, "CONFLICT", decodeError(t, response).Code)

			assert.Zero(t, countAllCreditAccounts(t))
			assert.Zero(t, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"))
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			var pending int
			err := testDB.QueryRow(ctx, "SELECT count(*) FROM bnpl.credit_requests WHERE customer_id=$1", bp.CustomerID).Scan(&pending)
			require.NoError(t, err)
			assert.Zero(t, pending, "an inactive profile must not start a credit request")

			profile, found := queryCustomerProfile(t, bp.ExternalCustomerID)
			require.True(t, found)
			assert.Equal(t, string(tt.status), profile.Status, "the profile status must remain unchanged")
		})
	}
}

// -----------------------------------------------------------------------------
// 4. Sequential repeated request
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_RepeatedRequest_IsIdempotent(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)

	first := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusCreated, first.StatusCode)
	firstData, _ := decodeSuccess[assignInitialLimitDataDTO](t, first)
	require.Equal(t, "created", firstData.Result)
	require.NotNil(t, firstData.CreditLimit)

	second := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusOK, second.StatusCode, "a repeated assignment while the limit is still active must be idempotent")
	secondData, secondMeta := decodeSuccess[assignInitialLimitDataDTO](t, second)
	assert.Equal(t, "already_assigned", secondData.Result)
	assert.Equal(t, "CUSTOMER_INITIAL_CREDIT_LIMIT_ASSIGNED", secondMeta.Code)

	require.NotNil(t, secondData.CreditLimit)
	assert.Equal(t, firstData.CreditLimit.AmountMinor, secondData.CreditLimit.AmountMinor)
	assert.Equal(t, firstData.CreditLimit.Currency, secondData.CreditLimit.Currency)
	assert.Equal(t, firstData.CreditLimit.Status, secondData.CreditLimit.Status)
	assert.True(t, firstData.CreditLimit.EffectiveFrom.Equal(secondData.CreditLimit.EffectiveFrom))

	assert.Equal(t, 1, countAllCreditAccounts(t), "exactly one credit account must exist")
	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID), "exactly one active credit account must exist")
	assert.Equal(t, 1, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"), "no duplicate credit limit decision may be created")

	rows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, rows, 1)
	assert.Equal(t, "active", rows[0].Status)
	require.Len(t, queryCreditTransactionsByAccountID(t, rows[0].ID), 1)
}

// -----------------------------------------------------------------------------
// 5. Refresh after expiration
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_ExpiredLimit_IsRefreshed(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)

	first := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusCreated, first.StatusCode)
	firstData, _ := decodeSuccess[assignInitialLimitDataDTO](t, first)
	require.NotNil(t, firstData.CreditLimit)

	firstRows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, firstRows, 1)
	accountID := firstRows[0].ID
	oldDecisionID := firstRows[0].LastLimitDecisionID

	expireCreditAccount(t, accountID, time.Now().Add(-1*time.Hour))

	second := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusCreated, second.StatusCode, "a fresh assignment must be created once the active limit has expired")
	secondData, _ := decodeSuccess[assignInitialLimitDataDTO](t, second)
	assert.Equal(t, "created", secondData.Result)
	require.NotNil(t, secondData.CreditLimit)

	assert.Equal(t, uint64(staticInitialLimitAmountMinor), secondData.CreditLimit.AmountMinor)
	assert.Equal(t, staticInitialLimitCurrency, secondData.CreditLimit.Currency)
	assert.Equal(t, "active", secondData.CreditLimit.Status)
	assert.Contains(t, secondData.CreditLimitDecision.ReasonCodes, staticInitialLimitReason)

	rows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, rows, 1, "refresh must update the single CreditAccount row, not create a second account")
	row := rows[0]
	assert.Equal(t, accountID, row.ID)
	assert.Equal(t, "active", row.Status)
	assert.Equal(t, uint64(0), row.ExposureAmountMinor, "limit refresh must not mutate exposure")
	assert.NotEqual(t, oldDecisionID, row.LastLimitDecisionID, "the refresh must be authorized by its own governed decision")
	assertNonZeroTime(t, row.EffectiveFrom)
	require.NotNil(t, row.ExpiresAt)
	assert.WithinDuration(
		t,
		row.EffectiveFrom.Add(staticInitialLimitValidFor),
		*row.ExpiresAt,
		time.Minute,
		"the refreshed limit's validity window must match the managed policy",
	)

	txs := queryCreditTransactionsByAccountID(t, accountID)
	require.Len(t, txs, 2, "initial assignment and refresh must each append a CreditTransaction")
	assert.Equal(t, "limit_set", txs[0].Type)
	assert.Equal(t, oldDecisionID.UUID(), txs[0].ReferenceID)
	assert.Equal(t, "limit_set", txs[1].Type)
	assert.Equal(t, row.LastLimitDecisionID.UUID(), txs[1].ReferenceID)

	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID), "exactly one current account may exist after a refresh")
	assert.Equal(t, 2, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"), "exactly two decisions: the original assignment and the refresh")
}

// -----------------------------------------------------------------------------
// 6. Authorization: permission bnpl:creditlimits:create:self required
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_RequiresCreditCreatePermission(t *testing.T) {
	t.Run("wrong permission is forbidden", func(t *testing.T) {
		resetDatabase(t)

		bp := createActiveCustomerProfile(t)
		headers := authHeaders(bp.SubjectID, permission.DecisionsReadSelf.Code)
		response := assignInitialLimit(t, headers)
		require.Equal(t, http.StatusForbidden, response.StatusCode)

		errResp := decodeError(t, response)
		assert.Equal(t, "FORBIDDEN", errResp.Code)

		assert.Equal(t, 0, countAllCreditAccounts(t))
		assert.Equal(t, 0, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"))

		profile, found := queryCustomerProfile(t, bp.ExternalCustomerID)
		require.True(t, found)
		assert.Equal(t, "active", profile.Status)
	})

	t.Run("payments:start:self permission is forbidden", func(t *testing.T) {
		resetDatabase(t)

		bp := createActiveCustomerProfile(t)
		headers := authHeaders(bp.SubjectID, permission.PaymentsStartSelf.Code)
		response := assignInitialLimit(t, headers)
		require.Equal(t, http.StatusForbidden, response.StatusCode)

		assert.Equal(t, 0, countAllCreditAccounts(t))
	})

	t.Run("credit-limits:create:self is allowed", func(t *testing.T) {
		resetDatabase(t)

		bp := createActiveCustomerProfile(t)
		response := assignInitialLimit(t, creditHeadersFor(bp))
		require.Equal(t, http.StatusCreated, response.StatusCode)

		data, _ := decodeSuccess[assignInitialLimitDataDTO](t, response)
		assert.Equal(t, "created", data.Result)
		require.NotNil(t, data.CreditLimit)
		assert.Equal(t, uint64(staticInitialLimitAmountMinor), data.CreditLimit.AmountMinor)

		assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID))
		rows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
		require.Len(t, rows, 1)
	})

	t.Run("credit permission among others is allowed", func(t *testing.T) {
		resetDatabase(t)

		bp := createActiveCustomerProfile(t)
		headers := authHeaders(
			bp.SubjectID,
			permission.DecisionsReadSelf.Code,
			permission.CreditLimitsCreateSelf.Code,
		)

		response := assignInitialLimit(t, headers)
		require.Equal(t, http.StatusCreated, response.StatusCode)

		data, _ := decodeSuccess[assignInitialLimitDataDTO](t, response)
		assert.Equal(t, "created", data.Result)
	})
}

// -----------------------------------------------------------------------------
// 7. Missing and invalid authentication headers
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_MissingOrInvalidHeaders(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(headers map[string]string) map[string]string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "missing subject id",
			mutate:     func(h map[string]string) map[string]string { return withoutHeader(h, header.AuthSubjectID) },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "malformed subject id",
			mutate:     func(h map[string]string) map[string]string { return withHeader(h, header.AuthSubjectID, "not-a-uuid") },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "blank subject id",
			mutate:     func(h map[string]string) map[string]string { return withHeader(h, header.AuthSubjectID, "   ") },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "missing tenant id",
			mutate:     func(h map[string]string) map[string]string { return withoutHeader(h, header.AuthTenantID) },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "malformed tenant id",
			mutate:     func(h map[string]string) map[string]string { return withHeader(h, header.AuthTenantID, "not-a-uuid") },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "missing context id",
			mutate:     func(h map[string]string) map[string]string { return withoutHeader(h, header.AuthContextID) },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "malformed context id",
			mutate:     func(h map[string]string) map[string]string { return withHeader(h, header.AuthContextID, "not-a-uuid") },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "missing permissions",
			mutate:     func(h map[string]string) map[string]string { return withoutHeader(h, header.AuthPermissions) },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name:       "blank permissions",
			mutate:     func(h map[string]string) map[string]string { return withHeader(h, header.AuthPermissions, "   ") },
			wantStatus: http.StatusUnauthorized,
			wantCode:   "UNAUTHORIZED",
		},
		{
			name: "authenticated but wrong permission",
			mutate: func(h map[string]string) map[string]string {
				return withHeader(h, header.AuthPermissions, permission.DecisionsReadSelf.Code)
			},
			wantStatus: http.StatusForbidden,
			wantCode:   "FORBIDDEN",
		},
		{
			name: "unregistered subject has no Customer",
			mutate: func(h map[string]string) map[string]string {
				return withHeader(h, header.AuthSubjectID, uuid.NewString())
			},
			wantStatus: http.StatusNotFound,
			wantCode:   "RESOURCE_NOT_FOUND",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetDatabase(t)

			bp := createActiveCustomerProfile(t)
			headers := tt.mutate(creditHeadersFor(bp))

			response := assignInitialLimit(t, headers)
			require.Equal(t, tt.wantStatus, response.StatusCode)

			errResp := decodeError(t, response)
			assert.Equal(t, tt.wantCode, errResp.Code)

			assert.Equal(t, 0, countAllCreditAccounts(t))
		})
	}
}

// -----------------------------------------------------------------------------
// 8. Request body is ignored (no bind)
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_RequestBody_IsIgnored(t *testing.T) {
	tests := []struct {
		name    string
		rawBody []byte
		payload map[string]any
	}{
		{
			name:    "nil body (no content)",
			rawBody: nil,
		},
		{
			name:    "empty body",
			rawBody: []byte{},
		},
		{
			name:    "malformed json is ignored",
			rawBody: []byte(`{"customer_id":`),
		},
		{
			name:    "legacy customer_id body is ignored",
			payload: map[string]any{"customer_id": uuid.NewString()},
		},
		{
			name:    "unrelated json object is ignored",
			payload: map[string]any{"foo": "bar", "amount": 123},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetDatabase(t)

			bp := createActiveCustomerProfile(t)
			headers := creditHeadersFor(bp)

			var response *http.Response
			switch {
			case tt.payload != nil:
				response = postJSON(t, customerCreditLimitsPath, headers, tt.payload)

			default:
				response = doRequest(
					t,
					http.MethodPost,
					customerCreditLimitsPath,
					headers,
					tt.rawBody,
				)
			}
			require.Equal(t, http.StatusCreated, response.StatusCode)

			data, _ := decodeSuccess[assignInitialLimitDataDTO](t, response)
			assert.Equal(t, "created", data.Result)
			require.NotNil(t, data.CreditLimit)
			assert.Equal(t, uint64(staticInitialLimitAmountMinor), data.CreditLimit.AmountMinor)
			assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID))
		})
	}
}

// -----------------------------------------------------------------------------
// 10. Trace propagation
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_TraceHeaders_GeneratedWhenAbsent(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)
	response := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusCreated, response.StatusCode)
	drainAndClose(response)

	assertTraceHeadersGenerated(t, response.Header)
}

func TestE2E_CustomerCreditLimit_TraceHeaders_ServerTracePreservesRequestAndCorrelation(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)
	headers := withHeader(
		withHeader(
			withHeader(creditHeadersFor(bp), header.TraceID, "client-trace-id"),
			header.RequestID, "client-request-id",
		),
		header.CorrelationID, "client-correlation-id",
	)

	response := assignInitialLimit(t, headers)
	require.Equal(t, http.StatusCreated, response.StatusCode)
	defer response.Body.Close()

	var envelope successEnvelope[assignInitialLimitDataDTO]
	require.NoError(t, json.NewDecoder(response.Body).Decode(&envelope))

	serverTraceID := response.Header.Get(header.TraceID)
	require.NotEmpty(t, serverTraceID)
	assert.NotEqual(t, "client-trace-id", serverTraceID)
	assert.Equal(t, serverTraceID, envelope.Meta.TraceID)
	assert.Equal(t, "client-request-id", response.Header.Get(header.RequestID))
	assert.Equal(t, "client-correlation-id", response.Header.Get(header.CorrelationID))
}

// -----------------------------------------------------------------------------
// 11. Concurrency: identical concurrent requests for the same customer
// -----------------------------------------------------------------------------

// assertConcurrentCreditResponses checks the HTTP contract without requiring
// callers that find an in-flight allocation to pretend it has already finished.
func assertConcurrentCreditResponses(t *testing.T, statusCodes []int, responseBodies [][]byte) model.CreditRequestID {
	t.Helper()

	var requestID model.CreditRequestID
	createdCount, acceptedCount := 0, 0
	for i, status := range statusCodes {
		var envelope successEnvelope[assignInitialLimitDataDTO]
		raw := responseBodies[i]
		require.NoErrorf(
			t,
			json.Unmarshal(raw, &envelope),
			"response %d: HTTP %d: %s",
			i,
			status,
			raw,
		)

		data, meta := envelope.Data, envelope.Meta
		t.Logf(
			"response %d: HTTP %d, outcome=%s, code=%s, trace=%s, request=%+v, limit=%t",
			i,
			status,
			data.Result,
			meta.Code,
			meta.TraceID,
			data.CreditRequest,
			data.CreditLimit != nil,
		)
		require.Equalf(
			t,
			"success",
			meta.Status,
			"response %d: HTTP %d: %s",
			i,
			status,
			raw,
		)
		require.Equal(t, status, meta.StatusCode)
		require.NotEmpty(t, meta.TraceID)
		require.NotNil(t, data.CreditRequest, "the same authenticated customer owns this request")
		require.False(t, data.CreditRequest.ID.IsZero())
		require.NotZero(t, data.CreditRequest.RequestedAt)
		require.Empty(t, data.CreditRequest.ReasonCode)
		if requestID.IsZero() {
			requestID = data.CreditRequest.ID
		}

		require.Equal(t, requestID, data.CreditRequest.ID, "concurrent callers must see the same durable request")

		switch {
		case (status == http.StatusOK || status == http.StatusAccepted) && data.Result == "pending":
			require.Equal(t, string(serdser.SuccessCodeCreditRequestReceived), meta.Code)
			require.Contains(t, []model.CreditRequestStatus{
				model.PendingCreditRequestStatus, model.ProcessingCreditRequestStatus,
			}, data.CreditRequest.Status)
			require.Nil(t, data.CreditLimit)
			require.Empty(t, data.CreditLimitDecision.Outcome)
			if status == http.StatusAccepted {
				acceptedCount++
			}

		case status == http.StatusCreated && data.Result == "created":
			createdCount++
			assertConcurrentCreditGrantResponse(t, data, meta)

		case status == http.StatusOK && data.Result == "already_assigned":
			assertConcurrentCreditGrantResponse(t, data, meta)

		default:
			t.Fatalf("unexpected concurrent response %d: HTTP %d: %s", i, status, raw)
		}
	}

	require.NotEmpty(t, statusCodes)
	require.LessOrEqual(t, acceptedCount, 1, "at most one caller may create the pending request")
	require.LessOrEqual(t, createdCount, 1, "at most one caller may return a new grant")
	require.False(t, requestID.IsZero())

	// The processing owner can be a concurrent caller or the real worker.
	// Allow one 30-second fixture-worker interval, then fail on non-completion.
	require.EventuallyWithT(
		t,
		func(collect *assert.CollectT) {
			var status model.CreditRequestStatus
			err := testDB.QueryRow(t.Context(), `
				SELECT status FROM bnpl.credit_requests WHERE id = $1
			`, requestID).Scan(&status)
			require.NoError(collect, err)
			assert.Equal(collect, model.ApprovedCreditRequestStatus, status)
		},
		35*time.Second,
		100*time.Millisecond,
		"fixed allocation must finish on the same recorded request",
	)

	return requestID
}

func assertConcurrentCreditGrantResponse(t *testing.T, data assignInitialLimitDataDTO, meta serdser.SuccessMeta) {
	t.Helper()

	require.Equal(t, string(serdser.SuccessCodeCustomerInitialCreditLimitAssigned), meta.Code)
	require.Equal(t, model.ApprovedCreditRequestStatus, data.CreditRequest.Status)
	require.NotNil(t, data.CreditLimit)
	assert.Equal(t, uint64(staticInitialLimitAmountMinor), data.CreditLimit.AmountMinor)
	assert.Equal(t, staticInitialLimitCurrency, data.CreditLimit.Currency)
	assert.Equal(t, "active", data.CreditLimit.Status)
	assert.Equal(t, "limit_set", data.CreditLimitDecision.Outcome)
}

func assertCreditRequestGrant(
	t *testing.T,
	requestID model.CreditRequestID,
	customerID model.CustomerID,
	account creditAccountRow,
	expectedGrants int,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var status string
	var requestDecision model.DecisionID
	var leaseCleared, sameOwnerScope, finished bool
	err := testDB.QueryRow(ctx, `
		SELECT r.status, r.decision_id,
		       r.lease_token IS NULL AND r.lease_until IS NULL AND r.queue_source IS NULL AND r.next_attempt_at IS NULL,
		       r.credit_owner_id = p.credit_owner_id AND r.external_customer_id = p.external_customer_id
		           AND r.credit_scope = COALESCE(o.credit_scope, 'personal')
		           AND r.scope_generation = o.scope_generation AND r.membership_id IS NULL,
		       r.completed_at IS NOT NULL
		FROM bnpl.credit_requests r
		JOIN bnpl.customer_profiles p ON p.id = r.customer_id
		JOIN bnpl.credit_owners o ON o.id = r.credit_owner_id
		WHERE r.id = $1 AND r.customer_id = $2 AND r.credit_kind = 'pay_in_installments' AND r.currency = 'IRR'
	`, requestID, customerID).Scan(&status, &requestDecision, &leaseCleared, &sameOwnerScope, &finished)
	require.NoError(t, err, "fixed allocation must finish after all HTTP calls have joined")

	assert.Equal(t, string(model.ApprovedCreditRequestStatus), status)
	assert.Equal(t, account.LastLimitDecisionID, requestDecision)
	assert.True(t, leaseCleared)
	assert.True(t, sameOwnerScope)
	assert.True(t, finished)
	assert.Equal(t, uint64(staticInitialLimitAmountMinor), account.AmountMinor)
	assert.Equal(t, staticInitialLimitCurrency, account.Currency)
	assert.Equal(t, "active", account.Status)
	assert.Equal(t, expectedGrants, countDecisionsByTargetAndType(t, "customer_profile", customerID.UUID(), "credit_limit"))

	var requests, openRequests, matchingAuditEvents int
	err = testDB.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE status IN ('pending', 'processing'))
		FROM bnpl.credit_requests WHERE customer_id = $1 AND credit_kind = 'pay_in_installments'
	`, customerID).Scan(&requests, &openRequests)
	require.NoError(t, err)

	err = testDB.QueryRow(ctx, `
		SELECT count(*) FROM bnpl.integration_outbox
		WHERE message_key = $1
		  AND payload->'data'->'metadata'->>'decision_id' = $2
	`, account.ID.String(), requestDecision.String()).Scan(&matchingAuditEvents)
	require.NoError(t, err)

	assert.Equal(t, expectedGrants, requests)
	assert.Zero(t, openRequests)
	assert.Equal(t, 1, matchingAuditEvents)
	journal := queryCreditTransactionsByAccountID(t, account.ID)
	require.Len(t, journal, expectedGrants)
	assert.Equal(t, requestDecision.UUID(), journal[len(journal)-1].ReferenceID)
}

func TestE2E_CustomerCreditLimit_ConcurrentIdenticalRequests(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)
	headers := creditHeadersFor(bp)

	const concurrency = 8

	var wg sync.WaitGroup
	statusCodes := make([]int, concurrency)
	responseBodies := make([][]byte, concurrency)
	requestErrs := make([]error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			request, reqErr := http.NewRequest(http.MethodPost, e2eBaseURL+customerCreditLimitsPath, nil)
			if reqErr != nil {
				requestErrs[idx] = reqErr
				return
			}

			for name, value := range headers {
				request.Header.Set(name, value)
			}

			response, doErr := e2eClient.Do(request)
			if doErr != nil {
				requestErrs[idx] = doErr
				return
			}

			raw, readErr := readAndClose(response)
			if readErr != nil {
				requestErrs[idx] = readErr
				return
			}

			statusCodes[idx] = response.StatusCode
			responseBodies[idx] = raw
		}(i)
	}
	wg.Wait()

	for i, err := range requestErrs {
		require.NoErrorf(t, err, "concurrent request %d failed", i)
	}

	requestID := assertConcurrentCreditResponses(t, statusCodes, responseBodies)

	assert.Equal(t, 1, countAllCreditAccounts(t), "exactly one credit-account row must be persisted")
	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID))
	assert.Equal(t, 1, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"), "exactly one related credit-limit decision must be persisted")

	rows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, rows, 1)
	assertCreditRequestGrant(
		t,
		requestID,
		bp.CustomerID,
		rows[0],
		1,
	)
}

// -----------------------------------------------------------------------------
// 12. Concurrency: identical concurrent refresh requests after expiry
// -----------------------------------------------------------------------------

func TestE2E_CustomerCreditLimit_ConcurrentRefreshRequests(t *testing.T) {
	resetDatabase(t)

	bp := createActiveCustomerProfile(t)

	first := assignInitialLimit(t, creditHeadersFor(bp))
	require.Equal(t, http.StatusCreated, first.StatusCode)
	firstData, _ := decodeSuccess[assignInitialLimitDataDTO](t, first)
	require.NotNil(t, firstData.CreditLimit)

	firstRows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, firstRows, 1)
	accountID := firstRows[0].ID
	originalDecisionID := firstRows[0].LastLimitDecisionID

	expireCreditAccount(t, accountID, time.Now().Add(-1*time.Hour))

	headers := creditHeadersFor(bp)

	const concurrency = 8

	var wg sync.WaitGroup
	statusCodes := make([]int, concurrency)
	responseBodies := make([][]byte, concurrency)
	requestErrs := make([]error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			request, reqErr := http.NewRequest(http.MethodPost, e2eBaseURL+customerCreditLimitsPath, bytes.NewReader(nil))
			if reqErr != nil {
				requestErrs[idx] = reqErr
				return
			}

			for name, value := range headers {
				request.Header.Set(name, value)
			}

			response, doErr := e2eClient.Do(request)
			if doErr != nil {
				requestErrs[idx] = doErr
				return
			}

			raw, readErr := readAndClose(response)
			if readErr != nil {
				requestErrs[idx] = readErr
				return
			}

			statusCodes[idx] = response.StatusCode
			responseBodies[idx] = raw
		}(i)
	}
	wg.Wait()

	for i, err := range requestErrs {
		require.NoErrorf(t, err, "concurrent refresh request %d failed", i)
	}

	requestID := assertConcurrentCreditResponses(t, statusCodes, responseBodies)

	rows := queryCreditAccountsByCustomerID(t, bp.CustomerID)
	require.Len(t, rows, 1, "refresh must keep a single CreditAccount row")
	row := rows[0]
	assert.Equal(t, accountID, row.ID)
	assert.Equal(t, "active", row.Status)
	assert.Equal(t, firstRows[0].ExposureAmountMinor, row.ExposureAmountMinor)
	assertCreditRequestGrant(
		t,
		requestID,
		bp.CustomerID,
		row,
		2,
	)
	assert.NotEqual(t, originalDecisionID, row.LastLimitDecisionID, "the refresh must be authorized by its own decision, distinct from the original assignment")

	txs := queryCreditTransactionsByAccountID(t, accountID)
	require.Len(t, txs, 2)

	assert.Equal(t, 1, countActiveCreditAccountsByCustomerID(t, bp.CustomerID))
	assert.Equal(t, 2, countDecisionsByTargetAndType(t, "customer_profile", bp.CustomerID.UUID(), "credit_limit"),
		"exactly two decisions: the original assignment and the refresh")

	refreshDecision := queryDecisionByID(t, row.LastLimitDecisionID)
	assert.Equal(t, "credit_limit", refreshDecision.Type)
	assert.Equal(t, "customer_profile", refreshDecision.TargetType)
	assert.Equal(t, bp.CustomerID.UUID(), refreshDecision.TargetID)
	assert.Equal(t, "limit_set", refreshDecision.Outcome, "an approved credit-limit assignment is persisted with the limit_set outcome")
	assert.Equal(t, staticInitialLimitPolicyID, refreshDecision.PolicyID)
	assert.Equal(t, staticInitialLimitVersion, refreshDecision.PolicyVersion)
	assert.Contains(t, refreshDecision.ReasonCodes, staticInitialLimitReason)
}
