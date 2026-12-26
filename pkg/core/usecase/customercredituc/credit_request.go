package customercredituc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

const creditRequestLease = 2 * time.Minute
const creditRequestRetry = time.Minute
const creditRequestRetryMax = 30 * time.Minute

// Credit request timeouts and temporary refusals are retried with bounded
// backoff. Stable per-request jitter avoids synchronized periodic retries.
func creditRequestRetryAt(r model.CreditRequest, now time.Time, base time.Duration) time.Time {
	delay := base
	for i := 1; i < r.AttemptCount && delay < creditRequestRetryMax; i++ {
		delay *= 2
	}

	id := r.ID.UUID()
	jitter := time.Duration(id[0]%31) * time.Second
	if delay+jitter >= creditRequestRetryMax {
		return now.Add(creditRequestRetryMax - jitter)
	}

	return now.Add(delay + jitter)
}

func (uc *UseCase) lockRequestScope(ctx context.Context, tx repo.Tx, id model.CreditOwnerID) (model.CreditOwnerCreditState, error) {
	const op = "customercredituc.UseCase.lockRequestScope"

	if id.IsZero() {
		return model.CreditOwnerCreditState{}, cerr.InternalError(fmt.Errorf("%s: credit request scope fence is unavailable", op))
	}

	creditOwnersQ := uc.creditOwners.Tx(tx)
	state, err := creditOwnersQ.LockCreditState(ctx, id)
	if err != nil {
		return model.CreditOwnerCreditState{}, err
	}

	if state.CreditOwnerID != id || state.ScopeGeneration < 1 {
		return model.CreditOwnerCreditState{}, cerr.InternalError(fmt.Errorf("%s: credit owner scope generation is inconsistent", op))
	}

	if err := state.Validate(); err != nil {
		return model.CreditOwnerCreditState{}, cerr.InternalError(fmt.Errorf("%s: invalid credit scope state: %w", op, err))
	}

	return state, nil
}

func (uc *UseCase) allocationTx(ctx context.Context, fn func(context.Context, repo.Tx, repo.CreditAllocationTxQueryer) error) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			allocationQ := uc.creditAllocation.Tx(tx)
			return fn(ctx, tx, allocationQ)
		})
	})
}

// requestOutput exposes only the originating customer's request summary.
func requestOutput(r model.CreditRequest) AssignInitialLimitOutput {
	summary := r.Summary()
	result := AssignInitialLimitResultPending
	switch r.Status {
	case model.RejectedCreditRequestStatus:
		result = AssignInitialLimitResultDenied

	case model.CanceledCreditRequestStatus:
		result = AssignInitialLimitResultCanceled
	}

	return AssignInitialLimitOutput{Result: result, CreditRequest: &summary}
}

// sameDeniedAllocationRule distinguishes a former denial from a new version
// of the same administrative rule.
func sameDeniedAllocationRule(decision model.Decision, rule model.CreditAllocationRule) bool {
	return decision.Outcome == model.DeniedDecisionOutcome && decision.PolicyID == rule.ID.String() &&
		decision.PolicyVersion == fmt.Sprint(rule.Version)
}

// submitCreditRequest preserves the existing shared-credit enrollment path.
// Dormant requests are woken automatically when public assessment is enabled.
func (uc *UseCase) submitCreditRequest(ctx context.Context, input AssignInitialLimitInput) (AssignInitialLimitOutput, error) {
	kind := model.EffectiveCreditKind(input.CreditKind)
	if !kind.IsEnabled() {
		return AssignInitialLimitOutput{}, cerr.InvalidArgument(fmt.Errorf("invalid credit kind"))
	}

	identity, err := uc.resolveActiveExternalCustomerIdentity(ctx, input.SubjectID.AsExternalSubjectID())
	if err != nil {
		return AssignInitialLimitOutput{}, err
	}

	return uc.submitResolvedCreditRequest(ctx, input, kind, identity)
}

func (uc *UseCase) submitResolvedCreditRequest(
	ctx context.Context,
	input AssignInitialLimitInput,
	kind model.CreditKind,
	identity resolvedCustomerIdentity,
) (AssignInitialLimitOutput, error) {
	return uc.submitResolvedCreditRequestOnce(ctx, input, kind, identity, true)
}

func (uc *UseCase) submitResolvedCreditRequestOnce(
	ctx context.Context,
	input AssignInitialLimitInput,
	kind model.CreditKind,
	identity resolvedCustomerIdentity,
	recheckDormant bool,
) (AssignInitialLimitOutput, error) {
	const op = "customercredituc.UseCase.submitResolvedCreditRequestOnce"

	now := uc.clock.Now().UTC()
	uc.observer.LimitAssignmentAttempted(ctx, input.SubjectID.AsExternalSubjectID())
	var output AssignInitialLimitOutput
	var processID, dormantID model.CreditRequestID
	var profileID model.CustomerID
	err := uc.allocationTx(ctx, func(ctx context.Context, tx repo.Tx, q repo.CreditAllocationTxQueryer) error {
		if err := q.LockConfiguration(ctx, false); err != nil {
			return err
		}

		customerProfileQ := uc.customerProfile.Tx(tx)
		profile, err := uc.ensureCustomerProfileForInitialCredit(
			ctx,
			customerProfileQ,
			input.SubjectID.AsExternalSubjectID(),
			identity.ExternalCustomerID,
			identity.NationalCode,
			now,
		)
		if err != nil {
			return err
		}

		profileID = profile.ID
		state, err := uc.lockRequestScope(ctx, tx, profile.CreditOwnerID)
		if err != nil {
			return err
		}

		if !profile.IsActive() {
			return cerr.Conflict(fmt.Errorf("customer profile is not active"))
		}

		// Bind imported eligibility to the verified owner before enrollment.
		rule, err := uc.resolveAllocation(ctx, q, profile, identity.NationalCode, kind, model.IRRCurrency)
		if err != nil {
			return err
		}

		existing, err := uc.enrollExistingSharedCredit(
			ctx,
			tx,
			profile,
			model.IRRCurrency,
			kind,
			now,
			rule.Strategy,
		)
		if err != nil {
			return err
		}

		if existing != nil {
			output = *existing
			output.CreditRequest, err = uc.latestCreditRequest(ctx, tx, profile.ID, kind)
			return err
		}

		open, err := q.GetOpenRequest(ctx, profile.CreditOwnerID, kind, model.IRRCurrency)
		if err == nil {
			if !open.IsInScope(state) {
				return cerr.InternalError(fmt.Errorf("superseded credit request still open"))
			}

			if open.CustomerID != profile.ID {
				// An unrelated customer's request can only be revalidated for
				// cleanup. Never use this caller's evidence to process it.
				if recheckDormant && open.QueueSource == nil {
					dormantID = open.ID
				}

				output = AssignInitialLimitOutput{Result: AssignInitialLimitResultPending}
				return nil
			}

			output = requestOutput(open)
			// Only a queued request is ready for processing.
			if open.QueueSource != nil && open.NextAttemptAt != nil && !open.NextAttemptAt.After(now) {
				processID = open.ID
			}

			return nil
		}

		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return err
		}

		// A terminal explicit denial is replayed until its rule changes. A
		// mismatch may be followed by a new request with current verified identity.
		latest, err := q.GetLatestRequest(ctx, profile.ID, kind, model.IRRCurrency)
		if err == nil && latest.Status == model.RejectedCreditRequestStatus && latest.IsInScope(state) &&
			latest.ReasonCode == model.CreditRequestAllocationDeniedReason &&
			latest.AllocationRuleID != nil && *latest.AllocationRuleID == rule.ID &&
			latest.ExternalCustomerID == identity.ExternalCustomerID && latest.NationalCode == identity.NationalCode {
			if latest.DecisionID == nil {
				return cerr.InternalError(fmt.Errorf("terminal allocation denial is missing its decision"))
			}

			decisionQ2 := uc.decision.Tx(tx)
			denied, lookupErr := decisionQ2.GetByID(ctx, *latest.DecisionID)
			if lookupErr != nil {
				return lookupErr
			}

			// Overrides can publish a new version while retaining the rule ID.
			if sameDeniedAllocationRule(denied, rule) {
				output = requestOutput(latest)
				output.Decision = denied
				return nil
			}
		}

		if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return err
		}

		scope, generation, membership := state.CreditRequestScope()
		r := model.CreditRequest{CreditOwnerID: profile.CreditOwnerID, Scope: scope, ScopeGeneration: generation, MembershipID: membership,
			CustomerID: profile.ID, ExternalCustomerID: profile.ExternalCustomerID, NationalCode: identity.NationalCode,
			CreditKind: kind, Currency: model.IRRCurrency, RequestedAt: now}
		if rule.Strategy != model.DisabledCreditAllocationStrategy {
			source := model.NewCreditRequestQueueSource
			if rule.Scope != model.DefaultCreditAllocationScope {
				source = model.EligibilityCreditRequestQueueSource
			}

			r.QueueSource = &source
			r.NextAttemptAt = &now
		}

		r, err = q.InsertRequest(ctx, r)
		if err != nil {
			// Concurrent submit under the same credit owner races the open
			// unique index; surface the winner's request instead of an opaque
			// unique-violation internal error.
			// The owner fence serializes all valid submissions. A database
			// error is terminal for this transaction, not an excuse to issue
			// reads inside an aborted PostgreSQL transaction.
			return err
		}

		output = requestOutput(r)
		output.RequestCreated = true
		if r.QueueSource != nil {
			processID = r.ID
		}

		return nil
	})
	if err != nil {
		return AssignInitialLimitOutput{}, err
	}

	if !dormantID.IsZero() {
		checked, checkErr := uc.processCreditRequestWithDormantCheck(ctx, dormantID, true)
		if checkErr != nil {
			return AssignInitialLimitOutput{}, fmt.Errorf("%s: revalidate blocking dormant request: %w", op, checkErr)
		}

		if checked.Result == AssignInitialLimitResultCanceled || checked.Result == AssignInitialLimitResultDenied {
			return uc.submitResolvedCreditRequestOnce(ctx, input, kind, identity, false)
		}

		return output, nil
	}

	if !processID.IsZero() {
		processed, err := uc.processCreditRequest(ctx, processID)
		if err != nil {
			return AssignInitialLimitOutput{}, err
		}

		if processed.Result != "" {
			processed.RequestCreated = output.RequestCreated
			output = processed
		}
	}

	uc.observeAssignment(ctx, profileID, output)
	return output, nil
}

// ProcessDueCreditRequests is the bounded background entry point. A lease
// fences concurrent workers, and expiration makes interrupted work retryable.
func (uc *UseCase) ProcessDueCreditRequests(ctx context.Context, limit int) error {
	if limit < 1 || limit > 1000 {
		return cerr.InvalidArgument(fmt.Errorf("invalid credit request batch size"))
	}

	var rows []model.CreditRequest
	err := uc.allocationTx(ctx, func(ctx context.Context, _ repo.Tx, q repo.CreditAllocationTxQueryer) error {
		var err error
		if err := q.LockConfiguration(ctx, false); err != nil {
			return err
		}

		now := uc.clock.Now().UTC()
		// Avoid scanning dormant requests while both public products are off.
		// These reads share the same configuration fence as the queue operation.
		for _, kind := range offeredCreditKinds() {
			rule, err := q.GetRule(ctx, model.DefaultCreditAllocationScope, nil, nil, kind, model.IRRCurrency)
			if err != nil {
				return err
			}

			if rule.Strategy == model.RiskBasedCreditAllocationStrategy {
				if err := q.QueuePublicRequests(ctx, now, limit); err != nil {
					return err
				}

				break
			}
		}

		rows, err = q.ListDueRequests(ctx, now, limit)
		return err
	})
	if err != nil {
		return err
	}

	var firstErr error
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if _, err := uc.processCreditRequest(ctx, r.ID); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

func (uc *UseCase) processCreditRequest(ctx context.Context, id model.CreditRequestID) (AssignInitialLimitOutput, error) {
	return uc.processCreditRequestWithDormantCheck(ctx, id, false)
}

func (uc *UseCase) processCreditRequestWithDormantCheck(
	ctx context.Context,
	id model.CreditRequestID,
	dormantOnly bool,
) (AssignInitialLimitOutput, error) {
	var identityOnly bool
	var claimed model.CreditRequest
	var stopped model.CreditRequest
	var subject model.ExternalSubjectID
	err := uc.allocationTx(ctx, func(ctx context.Context, tx repo.Tx, q repo.CreditAllocationTxQueryer) error {
		candidate, err := q.GetRequest(ctx, id, false)
		if err != nil {
			return err
		}

		state, err := uc.lockRequestScope(ctx, tx, candidate.CreditOwnerID)
		if err != nil {
			return err
		}

		candidate, err = q.GetRequest(ctx, id, true)
		if err != nil {
			return err
		}

		if candidate.Status == model.CanceledCreditRequestStatus {
			stopped = candidate
			return nil
		}

		if candidate.Status == model.ApprovedCreditRequestStatus || candidate.Status == model.RejectedCreditRequestStatus {
			return nil
		}

		if !candidate.IsInScope(state) {
			return cerr.InternalError(fmt.Errorf("superseded credit request still open"))
		}

		identityOnly = candidate.QueueSource == nil
		if dormantOnly && !identityOnly {
			// A policy wake raced the caller; leave allocation to the worker.
			return nil
		}

		now := uc.clock.Now().UTC()
		if identityOnly {
			if !dormantOnly && candidate.Status != model.ProcessingCreditRequestStatus {
				return nil
			}

			claimed, err = q.ClaimDormantRequest(ctx, id, now, now.Add(creditRequestLease))
		} else {
			claimed, err = q.ClaimRequest(ctx, id, now, now.Add(creditRequestLease))
		}

		if err != nil {
			return err
		}

		if allowed, _ := purchasegate.Evaluate(state); !identityOnly && !allowed {
			next := creditRequestRetryAt(claimed, now, 5*time.Minute)
			stopped, err = q.FinishRequest(
				ctx,
				claimed,
				model.PendingCreditRequestStatus,
				model.CreditRequestMembershipRestrictedReason,
				nil,
				nil,
				&next,
				now,
			)
			return err
		}

		profileQ := uc.customerProfile.Tx(tx)
		profile, err := profileQ.LockByID(ctx, claimed.CustomerID)
		if err != nil {
			return err
		}

		if profile.ExternalCustomerID != claimed.ExternalCustomerID ||
			profile.CreditOwnerID != claimed.CreditOwnerID || profile.ExternalSubjectID.IsZero() {
			return creditRequestIdentityMismatchError()
		}

		subject = profile.ExternalSubjectID

		return nil
	})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return AssignInitialLimitOutput{}, nil
	}

	if err != nil {
		return AssignInitialLimitOutput{}, err
	}

	if !stopped.ID.IsZero() {
		return requestOutput(stopped), nil
	}

	if claimed.ID.IsZero() {
		return AssignInitialLimitOutput{}, nil
	}

	// Revalidate the original account's Subject outside the claim transaction.
	resolved, resolveErr := uc.customerResolver.ResolveBySubject(ctx, extcustomer.ResolveBySubjectInput{SubjectID: subject})
	level, identityErr := classifyCreditRequestIdentity(claimed, resolved, resolveErr)
	switch level {
	case creditRequestIdentityMismatch:
		return uc.finishRequestWithoutGrant(
			ctx,
			claimed,
			model.RejectedCreditRequestStatus,
			model.CreditRequestIdentityMismatchReason,
			nil,
		)

	case creditRequestIdentityEvidenceMissing:
		return uc.finishRequestWithoutGrant(
			ctx,
			claimed,
			model.CanceledCreditRequestStatus,
			model.CreditRequestIdentityEvidenceMissingReason,
			nil,
		)

	case creditRequestIdentityRetry, creditRequestIdentityInvalidReply:
		reason := "IDENTITY_REVALIDATION_DEFERRED"
		if level == creditRequestIdentityInvalidReply {
			reason = "CUSTOMER_REFERENCE_CONTRACT_ERROR"
		}

		retry := creditRequestRetryAt(claimed, uc.clock.Now().UTC(), creditRequestRetry)
		result, retryErr := uc.finishCreditRequestWithoutGrant(
			ctx,
			claimed,
			model.PendingCreditRequestStatus,
			reason,
			&retry,
			identityOnly,
		)
		if level == creditRequestIdentityInvalidReply {
			return result, errors.Join(identityErr, retryErr)
		}

		return result, retryErr
	}

	if identityOnly {
		// Current evidence is still valid. Keep waiting for the allocation
		// policy, unless an independent policy wake queued the request.
		return uc.finishCreditRequestWithoutGrant(
			ctx,
			claimed,
			model.PendingCreditRequestStatus,
			claimed.ReasonCode,
			nil,
			true,
		)
	}

	output, err := uc.finalizeCreditRequest(ctx, claimed)
	if err != nil && ctx.Err() == nil {
		// If the failed transaction can be recovered, release the lease into
		// controlled backoff; otherwise lease expiry makes it retryable.
		next := creditRequestRetryAt(claimed, uc.clock.Now().UTC(), creditRequestRetry)
		if _, retryErr := uc.finishRequestWithoutGrant(
			ctx,
			claimed,
			model.PendingCreditRequestStatus,
			model.CreditRequestTechnicalRetryReason,
			&next,
		); retryErr != nil {
			return output, errors.Join(err, retryErr)
		}
	}

	return output, err
}

func (uc *UseCase) finishRequestWithoutGrant(ctx context.Context, r model.CreditRequest, status model.CreditRequestStatus, reason string, next *time.Time) (AssignInitialLimitOutput, error) {
	return uc.finishCreditRequestWithoutGrant(ctx, r, status, reason, next, false)
}

func (uc *UseCase) finishCreditRequestWithoutGrant(
	ctx context.Context,
	r model.CreditRequest,
	status model.CreditRequestStatus,
	reason string,
	next *time.Time,
	restoreDormant bool,
) (AssignInitialLimitOutput, error) {
	var output AssignInitialLimitOutput
	err := uc.allocationTx(ctx, func(ctx context.Context, tx repo.Tx, q repo.CreditAllocationTxQueryer) error {
		state, err := uc.lockRequestScope(ctx, tx, r.CreditOwnerID)
		if err != nil {
			return err
		}

		if !r.IsInScope(state) {
			current, err := q.GetRequest(ctx, r.ID, false)
			if err == nil && current.Status == model.CanceledCreditRequestStatus {
				output = requestOutput(current)
			}

			return err
		}

		var rule *model.CreditAllocationRuleID
		if restoreDormant {
			// Preserve the policy-wait marker and any wake committed while
			// Customer was in flight. Never manufacture a queue source.
			current, err := q.GetRequest(ctx, r.ID, true)
			if err != nil {
				return err
			}

			rule = current.AllocationRuleID
			if current.NextAttemptAt == nil || next == nil {
				next = current.NextAttemptAt
			}
		}

		current, err := q.FinishRequest(
			ctx,
			r,
			status,
			reason,
			nil,
			rule,
			next,
			uc.clock.Now().UTC(),
		)
		if err != nil {
			return err
		}

		output = requestOutput(current)
		return nil
	})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return AssignInitialLimitOutput{}, nil
	}

	return output, err
}

// finalizeCreditRequest holds the current configuration in a shared lock
// and the person in an exclusive lock through Decision, account, journal,
// request completion and audit outbox. Configuration cannot change between
// selecting the rule and committing a fixed limit.
func (uc *UseCase) finalizeCreditRequest(ctx context.Context, claimed model.CreditRequest) (AssignInitialLimitOutput, error) {
	var output AssignInitialLimitOutput
	err := uc.allocationTx(ctx, func(ctx context.Context, tx repo.Tx, q repo.CreditAllocationTxQueryer) error {
		if err := q.LockConfiguration(ctx, false); err != nil {
			return err
		}

		state, err := uc.lockRequestScope(ctx, tx, claimed.CreditOwnerID)
		if err != nil {
			return err
		}

		customerProfileQ := uc.customerProfile.Tx(tx)
		profile, err := customerProfileQ.LockByID(ctx, claimed.CustomerID)
		if err != nil {
			return err
		}

		r, err := q.GetRequest(ctx, claimed.ID, true)
		if err != nil {
			return err
		}

		if r.Status == model.CanceledCreditRequestStatus {
			output = requestOutput(r)
			return nil
		}

		if r.Status != model.ProcessingCreditRequestStatus {
			return nil
		}

		if !r.IsInScope(state) || !claimed.IsInScope(state) {
			return cerr.InternalError(fmt.Errorf("superseded credit request still open"))
		}

		now := uc.clock.Now().UTC()
		if r.LeaseToken == nil || claimed.LeaseToken == nil || *r.LeaseToken != *claimed.LeaseToken || r.LeaseUntil == nil || !r.LeaseUntil.After(now) {
			return nil
		}

		finish := func(status model.CreditRequestStatus, reason string, decision *model.DecisionID, rule *model.CreditAllocationRuleID, next *time.Time) error {
			completed, err := q.FinishRequest(ctx, r, status, reason, decision, rule, next, now)
			if err != nil {
				return err
			}

			summary := completed.Summary()
			if output.Result == "" {
				output = requestOutput(completed)
			} else {
				output.CreditRequest = &summary
			}

			return nil
		}
		if profile.CreditOwnerID != state.CreditOwnerID || profile.ExternalCustomerID != r.ExternalCustomerID {
			return finish(model.RejectedCreditRequestStatus, model.CreditRequestIdentityMismatchReason, nil, nil, nil)
		}

		if !profile.IsActive() {
			retry := creditRequestRetryAt(r, now, creditRequestRetry)
			return finish(model.PendingCreditRequestStatus, "CUSTOMER_NOT_ACTIVE", nil, nil, &retry)
		}

		if allowed, _ := purchasegate.Evaluate(state); !allowed {
			next := creditRequestRetryAt(r, now, 5*time.Minute)
			return finish(
				model.PendingCreditRequestStatus,
				model.CreditRequestMembershipRestrictedReason,
				nil,
				nil,
				&next,
			)
		}

		rule, err := uc.resolveAllocation(ctx, q, profile, r.NationalCode, r.CreditKind, r.Currency)
		if cerr.IsCode(err, cerr.CodeConflict) {
			return finish(model.RejectedCreditRequestStatus, model.CreditRequestIdentityMismatchReason, nil, nil, nil)
		}

		if err != nil {
			return err
		}

		// Existing capacity can be reused only by the original authenticated
		// request account. Another account cannot renew expired person credit.
		shared, err := uc.enrollExistingSharedCredit(
			ctx,
			tx,
			profile,
			r.Currency,
			r.CreditKind,
			now,
			rule.Strategy,
		)
		if err != nil {
			return err
		}

		if shared != nil {
			output = *shared
			return finish(model.ApprovedCreditRequestStatus, "", &shared.Decision.ID, nil, nil)
		}

		// Resolve current rules regardless of submission time or queue source.
		if r.QueueSource == nil || rule.Strategy == model.DisabledCreditAllocationStrategy {
			return finish(model.PendingCreditRequestStatus, "ALLOCATION_DEFERRED", nil, ruleReference(rule), nil)
		}

		if rule.Strategy == model.DenyCreditAllocationStrategy {
			ref := policy.Ref{ID: rule.ID.String(), Version: fmt.Sprint(rule.Version)}
			denial, err := uc.createRequestDenial(
				ctx,
				tx,
				r,
				profile,
				ref,
				model.CreditRequestAllocationDeniedReason,
				now,
			)
			if err != nil {
				return err
			}

			if err := uc.managedRuntime.RecordCreditAllocationDenial(
				ctx,
				tx,
				denial,
				r,
				rule,
			); err != nil {
				return err
			}

			output = AssignInitialLimitOutput{Result: AssignInitialLimitResultDenied, Decision: denial}
			return finish(
				model.RejectedCreditRequestStatus,
				model.CreditRequestAllocationDeniedReason,
				&denial.ID,
				ruleReference(rule),
				nil,
			)
		}

		// No placeholder scoring or default amount is allowed in the risk-based
		// path. A future assessor must execute outside this TX and recheck its rule.
		if rule.Strategy != model.FixedLimitCreditAllocationStrategy || rule.Scope == model.DefaultCreditAllocationScope {
			return finish(model.PendingCreditRequestStatus, "ASSESSOR_NOT_AVAILABLE", nil, ruleReference(rule), nil)
		}

		if err := uc.orgGuarantee.FenceForOwner(ctx, tx, profile.CreditOwnerID); err != nil {
			return err
		}

		selected, err := uc.managedRuntime.CurrentInitialCredit(
			ctx,
			tx,
			r.CreditKind,
			r.Currency,
			rule.Scope,
			profile.CreditOwnerID,
		)
		if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
			next := creditRequestRetryAt(r, now, 5*time.Minute)
			return finish(
				model.PendingCreditRequestStatus,
				model.CreditRequestPolicyUnconfiguredReason,
				nil,
				ruleReference(rule),
				&next,
			)
		}

		if err != nil {
			return err
		}

		assessment, err := uc.fixedLimitAssessment(rule, selected, now)
		if err != nil {
			return err
		}

		accountQ := uc.creditAccount.Tx(tx)
		if err := accountQ.ExpireDueByCustomerIDCurrencyAndKind(ctx, profile.ID, r.Currency, r.CreditKind, now); err != nil {
			return err
		}

		account, getErr := accountQ.LockByCustomerIDCurrencyAndKind(ctx, profile.ID, r.Currency, r.CreditKind)
		if getErr != nil && !cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
			return getErr
		}

		if getErr == nil && account.Status == model.RevokedCreditAccountStatus {
			const reason = "CREDIT_ACCOUNT_REVOKED"
			denial, err := uc.createRequestDenial(
				ctx,
				tx,
				r,
				profile,
				selected.Ref(),
				reason,
				now,
			)
			if err != nil {
				return err
			}

			var evidence []policymanagementuc.EvidenceInput
			if in, ok := policymanagementuc.InitialCreditEvidence(selected); ok {
				in.Facts["allocation_rule_id"] = rule.ID
				in.Facts["allocation_rule_version"] = rule.Version
				in.Facts["credit_account_id"] = account.ID
				in.Facts["credit_account_status"] = account.Status
				evidence = append(evidence, in)
			}

			if err := uc.managedRuntime.RecordSelectionEvidence(ctx, tx, denial, evidence...); err != nil {
				return err
			}

			output = AssignInitialLimitOutput{Result: AssignInitialLimitResultDenied, Decision: denial}
			return finish(
				model.RejectedCreditRequestStatus,
				reason,
				&denial.ID,
				ruleReference(rule),
				nil,
			)
		}

		previous := account
		if err := uc.orgGuarantee.AssertForLimit(
			ctx,
			tx,
			profile.CreditOwnerID,
			r.Currency,
			previous.ID,
			assessment.AmountMinor,
			now,
		); err != nil {
			reason := ""
			switch {
			case errors.Is(err, purchasegate.ErrGuaranteeRequired):
				reason = model.CreditRequestGuaranteeMissingReason

			case errors.Is(err, purchasegate.ErrGuaranteeCapacityExceeded):
				reason = model.CreditRequestCapacityUnavailableReason

			case errors.Is(err, purchasegate.ErrGuaranteeMembershipRestricted):
				reason = model.CreditRequestMembershipRestrictedReason

			default:
				return err
			}

			next := creditRequestRetryAt(r, now, 5*time.Minute)
			return finish(
				model.PendingCreditRequestStatus,
				reason,
				nil,
				ruleReference(rule),
				&next,
			)
		}

		// The request ID, not a mutable policy or account cycle, identifies the
		// immutable Decision. Completion and Decision are in the same transaction.
		key := "credit-request:" + r.ID.String()
		fingerprint, err := uc.fingerprintHasher.Hash(fmt.Sprintf("credit-request:v1:%s:%s:%s:%d:%s:%s", r.ID, rule.ID, r.CreditKind, assessment.AmountMinor, assessment.PolicyID, assessment.PolicyVersion))
		if err != nil {
			return err
		}

		if err := fingerprint.Validate(); err != nil {
			return err
		}

		decisionQ := uc.decision.Tx(tx)
		decision, err := decisionQ.Create(
			ctx,
			model.CreditLimitDecisionType,
			model.CustomerProfileDecisionTargetType,
			profile.ID.UUID(),
			model.LimitSetDecisionOutcome,
			assessment.ReasonCodes,
			assessment.PolicyID,
			assessment.PolicyVersion,
			profile.Jurisdiction,
			model.SystemDecisionActorType,
			nil,
			nil,
			nil,
			nil,
			now,
			now,
			key,
			fingerprint.String(),
		)
		if err != nil {
			return err
		}

		var evidence []policymanagementuc.EvidenceInput
		if in, ok := policymanagementuc.InitialCreditEvidence(selected); ok {
			in.Facts["allocation_rule_id"] = rule.ID
			in.Facts["allocation_rule_version"] = rule.Version
			in.Facts["approved_amount_minor"] = assessment.AmountMinor
			evidence = append(evidence, in)
		}

		if err := uc.managedRuntime.RecordSelectionEvidence(ctx, tx, decision, evidence...); err != nil {
			return err
		}

		expires := now.Add(assessment.ValidFor)

		if getErr == nil {
			account, err = accountQ.SetLimit(ctx, account.ID, assessment.AmountMinor, decision.ID, now, &expires, now)
		} else {
			account, err = accountQ.CreateWithLimitForKind(ctx, profile.ID, r.Currency, r.CreditKind, assessment.AmountMinor, decision.ID, now, &expires, now, now)
		}

		if err != nil {
			return err
		}

		journalType, journalAmount := limitChangeJournal(previous, getErr == nil, assessment.AmountMinor)
		if _, err = accountQ.AppendTransaction(ctx, account.ID, journalType, journalAmount, r.Currency, model.CreditAssessmentCreditTransactionReason, model.DecisionCreditTransactionReferenceType, decision.ID.UUID(), now, now); err != nil {
			return err
		}

		output = AssignInitialLimitOutput{Result: AssignInitialLimitResultCreated, Decision: decision, CreditLimit: &account}
		if err := finish(model.ApprovedCreditRequestStatus, "", &decision.ID, ruleReference(rule), nil); err != nil {
			return err
		}

		// TODO: After agreeing on the credit-granted notification types and
		// template variables with Notification, insert its command in this TX.
		// Do not send on pending, replay or shared-credit enrollment.
		outboxQ := uc.outbox.Tx(tx)
		return uc.insertAssignInitialLimitAuditOutbox(ctx, outboxQ, profile, output, assessment, now)
	})
	return output, err
}

// createRequestDenial records only governed, terminal business outcomes.
func (uc *UseCase) createRequestDenial(ctx context.Context, tx repo.Tx, r model.CreditRequest, profile model.CustomerProfile, ref policy.Ref, reason string, now time.Time) (model.Decision, error) {
	key := "credit-request:" + r.ID.String()
	fingerprint, err := uc.fingerprintHasher.Hash(fmt.Sprintf(
		"credit-request:denied:v1:%s:%s:%s:%s",
		r.ID,
		ref.ID,
		ref.Version,
		reason,
	))
	if err != nil {
		return model.Decision{}, err
	}

	if err := fingerprint.Validate(); err != nil {
		return model.Decision{}, err
	}

	decisionQ3 := uc.decision.Tx(tx)
	return decisionQ3.Create(
		ctx,
		model.CreditLimitDecisionType,
		model.CustomerProfileDecisionTargetType,
		profile.ID.UUID(),
		model.DeniedDecisionOutcome,
		[]string{reason},
		ref.ID,
		ref.Version,
		profile.Jurisdiction,
		model.SystemDecisionActorType,
		nil,
		nil,
		nil,
		nil,
		now,
		now,
		key,
		fingerprint.String(),
	)
}

// latestCreditRequest is a customer-scoped read; another account sharing
// the same person never receives the originator's identity or request ID.
func (uc *UseCase) latestCreditRequest(ctx context.Context, tx repo.Tx, customer model.CustomerID, kind model.CreditKind) (*model.CreditRequestSummary, error) {
	allocationQ := uc.creditAllocation.Tx(tx)
	r, err := allocationQ.GetLatestRequest(ctx, customer, kind, model.IRRCurrency)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	s := r.Summary()
	return &s, nil
}
