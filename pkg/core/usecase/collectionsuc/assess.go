package collectionsuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/audit"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// AssessBatchOutput reports one periodic collections assessment run.
type AssessBatchOutput struct {
	AssessedCount  int
	DefaultedCount int
	RecoveredCount int
	SkippedCount   int
	FailedCount    int
}

// AssessCustomerOutput reports the assessment outcome for one customer.
type AssessCustomerOutput struct {
	CustomerID            model.CustomerID
	Transition            AssessTransition
	EpisodeID             *model.DefaultEpisodeID
	OpeningDecisionID     *model.DecisionID
	ClosingDecisionID     *model.DecisionID
	HasPaymentUncertainty bool
}

// AssessTransition classifies the durable outcome of one customer assessment.
type AssessTransition string

// Known assessment transitions.
const (
	AssessTransitionNone      AssessTransition = "none"
	AssessTransitionDefaulted AssessTransition = "defaulted"
	AssessTransitionRecovered AssessTransition = "recovered"
	AssessTransitionBlocked   AssessTransition = "blocked"
)

// AssessBatch evaluates collections state for the next keyset page of candidates.
func (uc *UseCase) AssessBatch(ctx context.Context) (AssessBatchOutput, error) {
	const op = "collectionsuc.UseCase.AssessBatch"

	started := uc.clock.Now().UTC()
	var output AssessBatchOutput
	var customerFailures []error
	afterCustomerID := model.CustomerID{}

	for {
		var customerIDs []model.CustomerID

		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			installmentQ := uc.installment.Conn(conn)
			rows, listErr := installmentQ.ListCollectionsAssessmentCustomerPage(
				ctx,
				started,
				afterCustomerID,
				uc.batchSize,
			)
			if listErr != nil {
				return listErr
			}

			customerIDs = rows
			return nil
		})
		if err != nil {
			uc.businessMetrics.CollectionsAssessmentJobCompleted(ctx, "failure")
			uc.businessMetrics.CollectionsAssessmentJobDuration(ctx, uc.clock.Now().UTC().Sub(started))
			return output, fmt.Errorf("%s: list assessment candidates: %w", op, err)
		}

		if len(customerIDs) == 0 {
			break
		}

		for _, customerID := range customerIDs {
			result, assessErr := uc.AssessCustomer(ctx, customerID)
			output.AssessedCount++

			if assessErr != nil {
				output.FailedCount++
				if uc.onAssessmentFailure != nil {
					uc.onAssessmentFailure(ctx, customerID, assessErr)
				}

				if len(customerFailures) < 10 {
					customerFailures = append(customerFailures, fmt.Errorf(
						"customer_id=%s: %w",
						customerID.String(),
						assessErr,
					))
				}

				continue
			}

			switch result.Transition {
			case AssessTransitionDefaulted:
				output.DefaultedCount++

			case AssessTransitionRecovered:
				output.RecoveredCount++

			default:
				output.SkippedCount++
			}
		}

		afterCustomerID = customerIDs[len(customerIDs)-1]
		if len(customerIDs) < uc.batchSize {
			break
		}
	}

	outcome := AssessBatchOutcomeLabel(output.AssessedCount, output.FailedCount)

	uc.businessMetrics.CollectionsAssessmentJobCompleted(ctx, outcome)
	uc.businessMetrics.CollectionsAssessmentJobDuration(ctx, uc.clock.Now().UTC().Sub(started))
	uc.businessMetrics.CollectionsAssessmentCustomersObserved(ctx, output.AssessedCount)
	uc.businessMetrics.CollectionsDefaulted(ctx, output.DefaultedCount)
	uc.businessMetrics.CollectionsRecovered(ctx, output.RecoveredCount)
	uc.businessMetrics.CollectionsAssessmentSkipped(ctx, output.SkippedCount)

	if len(customerFailures) > 0 {
		return output, fmt.Errorf("%s: %d customer assessments failed (first %d): %w", op, output.FailedCount, len(customerFailures), errors.Join(customerFailures...))
	}

	return output, nil
}

// AssessBatchOutcomeLabel maps batch counts onto bounded job-completion labels.
func AssessBatchOutcomeLabel(assessedCount, failedCount int) string {
	if failedCount <= 0 {
		return "success"
	}

	if assessedCount > 0 && failedCount == assessedCount {
		return "failure"
	}

	return "partial_failure"
}

// AssessCustomer evaluates and, when needed, persists default entry or recovery
// for one customer inside a single transaction.
func (uc *UseCase) AssessCustomer(
	ctx context.Context,
	customerID model.CustomerID,
) (AssessCustomerOutput, error) {
	const op = "collectionsuc.UseCase.AssessCustomer"

	if customerID.IsZero() {
		return AssessCustomerOutput{}, cerr.InternalError(fmt.Errorf("%s: customer id is required", op))
	}

	now := uc.clock.Now().UTC()
	var output AssessCustomerOutput
	output.CustomerID = customerID

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			result, assessErr := uc.assessCustomerTx(ctx, tx, customerID, now)
			if assessErr != nil {
				return assessErr
			}

			output = result
			return nil
		})
	})
	if err != nil {
		return AssessCustomerOutput{}, err
	}

	return output, nil
}

// AssertNewCreditAllowed is a read-only eligibility guard for Checkout and
// Contract use cases. It checks active restrictions and live default
// eligibility without persisting Decisions, episodes, restrictions, cases, or
// outbox records. Collections state transitions remain the AssessCustomer /
// AssessBatch command path.
//
// Contract creation must acquire the legal-person lock before profile locks.
// The caller holds it through the eligibility read and new credit commitment.
// AssessCustomer acquires the same lock before writing restrictions.
func (uc *UseCase) AssertNewCreditAllowed(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	now time.Time,
) error {
	const op = "collectionsuc.UseCase.AssertNewCreditAllowed"

	if customerID.IsZero() {
		return cerr.InternalError(fmt.Errorf("%s: customer id is required", op))
	}

	now = now.UTC()

	restrictionQ := uc.customerRestriction.Tx(tx)
	activeRestrictions, err := restrictionQ.ListActiveForCreditOwner(ctx, customerID)
	if err != nil {
		return fmt.Errorf("%s: list active restrictions: %w", op, err)
	}

	for _, restriction := range activeRestrictions {
		if restriction.RestrictionType == model.NewCreditUsageCustomerRestrictionType {
			return managedCollectionsBlockFromDecision(restriction.OpeningDecisionID)
		}
	}

	episodeQ := uc.defaultEpisode.Tx(tx)
	anyDefault, err := episodeQ.HasActiveForCreditOwner(ctx, customerID)
	if err != nil {
		return fmt.Errorf("%s: check legal person defaults: %w", op, err)
	}

	if anyDefault {
		return newCreditUsageRestrictedError()
	}

	episode, episodeErr := episodeQ.GetActiveByCustomerID(ctx, customerID)
	if episodeErr == nil {
		return managedCollectionsBlockFromDecision(episode.OpeningDecisionID)
	}

	if !cerr.IsCode(episodeErr, cerr.CodeResourceNotFound) {
		return fmt.Errorf("%s: load active episode: %w", op, episodeErr)
	}

	installmentQ := uc.installment.Tx(tx)
	evaluation, factByID, evalErr := uc.evaluateObligationsWithFacts(
		ctx,
		tx,
		installmentQ,
		customerID,
		now,
		false,
	)
	if evalErr != nil {
		return fmt.Errorf("%s: evaluate live obligations: %w", op, evalErr)
	}

	if evaluation.BlocksNewCredit || evaluation.IsDefaultEligible {
		return managedCollectionsBlockFromEvaluation(evaluation, factByID)
	}

	if evaluation.HasUnresolvedCancellation || evaluation.HasUnresolvedAdjustment {
		return cerr.Conflict(fmt.Errorf("%s: unresolved contract cancellation blocks new credit", op))
	}

	obligations, err := installmentQ.ListCollectionsObligationsForCreditOwner(ctx, customerID)
	if err != nil {
		return fmt.Errorf("%s: check legal person obligations: %w", op, err)
	}

	personEvaluation, err := uc.versionedObligations(
		ctx,
		tx,
		obligations,
		now,
		false,
		nil,
	)
	if err != nil {
		return err
	}

	if personEvaluation.BlocksNewCredit || personEvaluation.IsDefaultEligible {
		personFactsByID := make(map[model.InstallmentID]repo.CollectionsObligation, len(obligations))
		for _, obligation := range obligations {
			personFactsByID[obligation.Installment.ID] = obligation
		}

		return managedCollectionsBlockFromEvaluation(personEvaluation, personFactsByID)
	}

	if personEvaluation.HasUnresolvedCancellation || personEvaluation.HasUnresolvedAdjustment {
		return cerr.Conflict(fmt.Errorf("%s: unresolved legal person obligation", op))
	}

	return nil
}

// LockCreditOwnerForCheckout holds the immutable person's row before any
// caller takes CustomerProfile, Decision, or Contract locks. The pre-lock
// lookup uses immutable identifiers and never calls an external service.
func (uc *UseCase) LockCreditOwnerForCheckout(
	ctx context.Context,
	tx repo.Tx,
	subjectID model.ExternalSubjectID,
) error {
	const op = "collectionsuc.UseCase.LockCreditOwnerForCheckout"

	customerProfileQ := uc.customerProfile.Tx(tx)
	profile, err := customerProfileQ.GetByExternalSubjectID(ctx, subjectID)
	if err != nil {
		return fmt.Errorf("%s: resolve identity subject: %w", op, err)
	}

	sharedCreditQ := uc.sharedCredit.Tx(tx)
	ownerID, err := sharedCreditQ.LockOwnerByCustomer(ctx, profile.ID)
	if err != nil {
		return fmt.Errorf("%s: lock credit owner: %w", op, err)
	}

	if ownerID.IsZero() || profile.CreditOwnerID.IsZero() || ownerID != profile.CreditOwnerID {
		return cerr.Conflict(fmt.Errorf("%s: immutable credit ownership mismatch", op))
	}

	return nil
}

func (uc *UseCase) assessCustomerTx(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	now time.Time,
) (AssessCustomerOutput, error) {
	const op = "collectionsuc.UseCase.assessCustomerTx"

	customerProfileQ := uc.customerProfile.Tx(tx)
	installmentQ := uc.installment.Tx(tx)
	decisionQ := uc.decision.Tx(tx)
	episodeQ := uc.defaultEpisode.Tx(tx)
	restrictionQ := uc.customerRestriction.Tx(tx)
	caseQ := uc.collectionsCase.Tx(tx)
	outboxQ := uc.outbox.Tx(tx)
	sharedCreditQ := uc.sharedCredit.Tx(tx)

	// Canonical order: credit owner -> customer -> default episode and
	// restriction. All accounts of one national code use the same first lock.
	ownerID, err := sharedCreditQ.LockOwnerByCustomer(ctx, customerID)
	if err != nil {
		return AssessCustomerOutput{}, fmt.Errorf("%s: lock credit owner: %w", op, err)
	}

	profile, err := customerProfileQ.LockByID(ctx, customerID)
	if err != nil {
		return AssessCustomerOutput{}, fmt.Errorf("%s: lock customer profile: %w", op, err)
	}

	if ownerID.IsZero() || profile.CreditOwnerID.IsZero() || ownerID != profile.CreditOwnerID {
		return AssessCustomerOutput{}, cerr.Conflict(fmt.Errorf("%s: legal-person ownership mismatch", op))
	}

	activeEpisode, episodeErr := episodeQ.LockActiveByCustomerID(ctx, customerID)
	currentlyDefaulted := false
	if episodeErr == nil {
		currentlyDefaulted = true
	} else if !cerr.IsCode(episodeErr, cerr.CodeResourceNotFound) {
		return AssessCustomerOutput{}, fmt.Errorf("%s: lock active episode: %w", op, episodeErr)
	}

	var selected collections.Policy
	if currentlyDefaulted {
		opening, loadErr := decisionQ.GetByID(ctx, activeEpisode.OpeningDecisionID)
		if loadErr != nil {
			return AssessCustomerOutput{}, loadErr
		}

		selected, loadErr = uc.historicalPolicy(ctx, tx, opening.PolicyID, opening.PolicyVersion)
		if loadErr != nil {
			return AssessCustomerOutput{}, loadErr
		}
	}

	evaluation, factByID, evalErr := uc.evaluateObligationsWithFacts(
		ctx, tx,
		installmentQ,
		customerID,
		now,
		currentlyDefaulted, selected,
	)
	if evalErr != nil {
		return AssessCustomerOutput{}, fmt.Errorf("%s: evaluate obligations: %w", op, evalErr)
	}

	output := AssessCustomerOutput{
		CustomerID:            customerID,
		Transition:            AssessTransitionNone,
		HasPaymentUncertainty: evaluation.HasPaymentUncertainty,
	}

	if currentlyDefaulted {
		episodeID := activeEpisode.ID
		output.EpisodeID = &episodeID
		openingID := activeEpisode.OpeningDecisionID
		output.OpeningDecisionID = &openingID

		if !evaluation.IsRecovered {
			output.Transition = AssessTransitionBlocked
			if appendErr := uc.appendNewDefaultEvidence(
				ctx, tx,
				episodeQ,
				activeEpisode,
				evaluation,
				factByID,
				now,
			); appendErr != nil {
				return AssessCustomerOutput{}, appendErr
			}

			// Record empty uncertainty too, so a later recurrence is a new transition.
			if noteErr := uc.notePaymentUncertainty(
				ctx,
				caseQ,
				activeEpisode,
				uncertainInstallmentIDs(evaluation, factByID),
				now,
			); noteErr != nil {
				return AssessCustomerOutput{}, noteErr
			}

			return output, nil
		}

		recovered, recoverErr := uc.recoverEpisode(
			ctx, tx,
			installmentQ,
			decisionQ,
			episodeQ,
			restrictionQ,
			caseQ,
			outboxQ,
			profile,
			activeEpisode,
			now,
		)
		if recoverErr != nil {
			return AssessCustomerOutput{}, recoverErr
		}

		output.Transition = AssessTransitionRecovered
		output.ClosingDecisionID = &recovered.ClosingDecisionID
		return output, nil
	}

	if !evaluation.IsDefaultEligible {
		return output, nil
	}

	opened, openErr := uc.openEpisode(
		ctx, tx,
		decisionQ,
		episodeQ,
		restrictionQ,
		caseQ,
		outboxQ,
		profile,
		evaluation,
		factByID,
		now,
	)
	if openErr != nil {
		return AssessCustomerOutput{}, openErr
	}

	output.Transition = AssessTransitionDefaulted
	output.EpisodeID = &opened.EpisodeID
	output.OpeningDecisionID = &opened.OpeningDecisionID
	output.HasPaymentUncertainty = evaluation.HasPaymentUncertainty
	return output, nil
}

func (uc *UseCase) evaluateObligations(
	ctx context.Context, tx repo.Tx,
	installmentQ repo.InstallmentQueryer,
	customerID model.CustomerID,
	now time.Time,
	currentlyDefaulted bool,
) (collections.Evaluation, error) {
	evaluation, _, err := uc.evaluateObligationsWithFacts(
		ctx, tx,
		installmentQ,
		customerID,
		now,
		currentlyDefaulted,
	)
	return evaluation, err
}

func (uc *UseCase) evaluateObligationsWithFacts(
	ctx context.Context, tx repo.Tx,
	installmentQ repo.InstallmentQueryer,
	customerID model.CustomerID,
	now time.Time,
	currentlyDefaulted bool,
	selected ...collections.Policy,
) (collections.Evaluation, map[model.InstallmentID]repo.CollectionsObligation, error) {
	const op = "collectionsuc.UseCase.evaluateObligationsWithFacts"

	obligations, err := installmentQ.ListCollectionsObligationsByCustomerID(ctx, customerID)
	if err != nil {
		return collections.Evaluation{}, nil, fmt.Errorf("%s: list obligations: %w", op, err)
	}

	factByID := make(map[model.InstallmentID]repo.CollectionsObligation, len(obligations))
	for _, row := range obligations {
		factByID[row.Installment.ID] = row
	}

	var episodePolicy collections.Policy
	if len(selected) > 0 {
		episodePolicy = selected[0]
	}

	evaluation, err := uc.versionedObligations(
		ctx,
		tx,
		obligations,
		now,
		currentlyDefaulted,
		episodePolicy,
	)
	if err != nil {
		return collections.Evaluation{}, nil, err
	}

	return evaluation, factByID, nil
}

func (uc *UseCase) appendNewDefaultEvidence(
	ctx context.Context, tx repo.Tx,
	episodeQ repo.DefaultEpisodeTxQueryer,
	episode model.DefaultEpisode,
	evaluation collections.Evaluation,
	factByID map[model.InstallmentID]repo.CollectionsObligation,
	now time.Time,
) error {
	const op = "collectionsuc.UseCase.appendNewDefaultEvidence"

	if len(evaluation.TriggerInstallmentIDs) == 0 {
		return nil
	}

	existing, err := episodeQ.ListTriggersByEpisodeID(ctx, episode.ID)
	if err != nil {
		return fmt.Errorf("%s: list existing triggers: %w", op, err)
	}

	seen := make(map[model.InstallmentID]struct{}, len(existing))
	for _, trigger := range existing {
		seen[trigger.InstallmentID] = struct{}{}
	}

	toAdd := make([]model.DefaultEpisodeTrigger, 0)
	for _, installmentID := range evaluation.TriggerInstallmentIDs {
		if _, ok := seen[installmentID]; ok {
			continue
		}

		row, ok := factByID[installmentID]
		if !ok {
			return cerr.InternalError(fmt.Errorf("%s: missing trigger installment %s", op, installmentID))
		}

		policy, resolveErr := uc.historicalPolicy(ctx, tx,
			row.Installment.CollectionsPolicyID,
			row.Installment.CollectionsPolicyVersion,
		)
		if resolveErr != nil {
			return cerr.InternalError(fmt.Errorf(
				"%s: resolve collections policy for installment %s: %w",
				op,
				installmentID,
				resolveErr,
			))
		}

		toAdd = append(toAdd, model.DefaultEpisodeTrigger{
			EpisodeID:                episode.ID,
			InstallmentID:            installmentID,
			DueAt:                    row.Installment.DueAt,
			GracePeriodDays:          row.Installment.GracePeriodDays,
			OverdueEligibleAt:        policy.Boundary(row.Installment),
			DefaultEligibleAt:        policy.DefaultBoundary(row.Installment),
			CollectionsPolicyID:      row.Installment.CollectionsPolicyID,
			CollectionsPolicyVersion: row.Installment.CollectionsPolicyVersion,
			DefaultAfterDays:         row.Installment.CollectionsDefaultAfterDays,
			DetectedAt:               now,
		})
	}

	if len(toAdd) == 0 {
		return nil
	}

	if err := episodeQ.AppendTriggers(ctx, episode.ID, toAdd); err != nil {
		return fmt.Errorf("%s: append triggers: %w", op, err)
	}

	return nil
}

func uncertainInstallmentIDs(
	evaluation collections.Evaluation,
	factByID map[model.InstallmentID]repo.CollectionsObligation,
) []model.InstallmentID {
	seen := make(map[model.InstallmentID]struct{})
	out := make([]model.InstallmentID, 0)

	appendUncertain := func(ids []model.InstallmentID) {
		for _, id := range ids {
			row, ok := factByID[id]
			if !ok || !row.HasUnresolvedPayment {
				continue
			}

			if _, exists := seen[id]; exists {
				continue
			}

			seen[id] = struct{}{}
			out = append(out, id)
		}
	}

	appendUncertain(evaluation.TriggerInstallmentIDs)
	appendUncertain(evaluation.UnsettledDueInstallmentIDs)

	return out
}

type openedEpisode struct {
	EpisodeID         model.DefaultEpisodeID
	OpeningDecisionID model.DecisionID
}

type recoveredEpisode struct {
	ClosingDecisionID model.DecisionID
}

func (uc *UseCase) openEpisode(
	ctx context.Context, tx repo.Tx,
	decisionQ repo.DecisionTxQueryer,
	episodeQ repo.DefaultEpisodeTxQueryer,
	restrictionQ repo.CustomerRestrictionTxQueryer,
	caseQ repo.CollectionsCaseTxQueryer,
	outboxQ repo.OutboxTxQueryer,
	profile model.CustomerProfile,
	evaluation collections.Evaluation,
	factByID map[model.InstallmentID]repo.CollectionsObligation,
	now time.Time,
) (openedEpisode, error) {
	const op = "collectionsuc.UseCase.openEpisode"

	// Episode identity scopes the Decision idempotency key so retries of the
	// same open attempt share one key, while a later default after recovery
	// begins a distinct episode/Decision chain.
	rawID, err := uc.nextUUID()
	if err != nil {
		return openedEpisode{}, err
	}

	episodeID := model.DefaultEpisodeID(rawID)
	restrictionID, err := uc.nextUUID()
	if err != nil {
		return openedEpisode{}, err
	}

	caseID, err := uc.nextUUID()
	if err != nil {
		return openedEpisode{}, err
	}

	eventID, err := uc.nextUUID()
	if err != nil {
		return openedEpisode{}, err
	}

	idempotencyKey := "collections_default_open:" + episodeID.String()

	if len(evaluation.TriggerInstallmentIDs) == 0 {
		return openedEpisode{}, cerr.InternalError(fmt.Errorf("%s: missing default trigger", op))
	}

	first, ok := factByID[evaluation.TriggerInstallmentIDs[0]]
	if !ok {
		return openedEpisode{}, cerr.InternalError(fmt.Errorf("%s: missing governing obligation", op))
	}

	governing, err := uc.historicalPolicy(ctx, tx, first.Installment.CollectionsPolicyID, first.Installment.CollectionsPolicyVersion)
	if err != nil {
		return openedEpisode{}, err
	}

	fingerprint, err := uc.openDecisionFingerprint(
		profile.ID,
		evaluation.TriggerInstallmentIDs,
		governing.ID(),
		governing.Version(),
	)
	if err != nil {
		return openedEpisode{}, fmt.Errorf("%s: fingerprint open decision: %w", op, err)
	}

	decision, err := decisionQ.Create(
		ctx,
		model.RestrictionDecisionType,
		model.CustomerProfileDecisionTargetType,
		profile.ID.UUID(),
		model.RestrictedDecisionOutcome,
		[]string{model.CollectionsDefaultEligibilityReachedDecisionReason},
		governing.ID(),
		governing.Version(),
		profile.Jurisdiction,
		model.SystemDecisionActorType,
		nil,
		nil,
		nil,
		nil,
		now,
		now,
		idempotencyKey,
		fingerprint,
	)
	if err != nil {
		return openedEpisode{}, fmt.Errorf("%s: create restriction decision: %w", op, err)
	}

	sources := make([]policymanagementuc.HistoricalEvidenceSource, 0, len(evaluation.TriggerInstallmentIDs))
	for _, id := range evaluation.TriggerInstallmentIDs {
		row, ok := factByID[id]
		if !ok {
			return openedEpisode{}, cerr.InternalError(fmt.Errorf("%s: missing trigger installment %s", op, id))
		}

		sources = append(sources, frozenCollectionsSource(row.Installment))
	}

	if err := uc.managedRuntime.RecordHistoricalEvidence(ctx, tx, decision, policymanagementuc.HistoricalEvidence{
		Family:  "collections",
		Sources: sources,
		Facts:   map[string]any{"trigger_installment_ids": evaluation.TriggerInstallmentIDs, "has_payment_uncertainty": evaluation.HasPaymentUncertainty},
	}); err != nil {
		return openedEpisode{}, err
	}

	triggers := make([]model.DefaultEpisodeTrigger, 0, len(evaluation.TriggerInstallmentIDs))
	for _, installmentID := range evaluation.TriggerInstallmentIDs {
		row, ok := factByID[installmentID]
		if !ok {
			return openedEpisode{}, cerr.InternalError(fmt.Errorf(
				"%s: missing trigger installment %s",
				op,
				installmentID,
			))
		}

		policy, resolveErr := uc.historicalPolicy(ctx, tx,
			row.Installment.CollectionsPolicyID,
			row.Installment.CollectionsPolicyVersion,
		)
		if resolveErr != nil {
			return openedEpisode{}, cerr.InternalError(fmt.Errorf(
				"%s: resolve collections policy for installment %s: %w",
				op,
				installmentID,
				resolveErr,
			))
		}

		triggers = append(triggers, model.DefaultEpisodeTrigger{
			EpisodeID:                episodeID,
			InstallmentID:            installmentID,
			DueAt:                    row.Installment.DueAt,
			GracePeriodDays:          row.Installment.GracePeriodDays,
			OverdueEligibleAt:        policy.Boundary(row.Installment),
			DefaultEligibleAt:        policy.DefaultBoundary(row.Installment),
			CollectionsPolicyID:      row.Installment.CollectionsPolicyID,
			CollectionsPolicyVersion: row.Installment.CollectionsPolicyVersion,
			DefaultAfterDays:         row.Installment.CollectionsDefaultAfterDays,
			DetectedAt:               now,
		})
	}

	episode, err := episodeQ.Create(ctx, repo.CreateDefaultEpisode{
		ID:                episodeID,
		CustomerID:        profile.ID,
		OpeningDecisionID: decision.ID,
		StartedAt:         now,
		CreatedAt:         now,
		UpdatedAt:         now,
		Triggers:          triggers,
	})
	if err != nil {
		// Unique violations abort the PostgreSQL transaction. Callers retry after
		// the winning assessment commits; customer LockByID serializes normal paths.
		return openedEpisode{}, fmt.Errorf("%s: create default episode: %w", op, err)
	}

	episodeIDPtr := episode.ID
	_, err = restrictionQ.Create(ctx, repo.CreateCustomerRestriction{
		ID:                model.CustomerRestrictionID(restrictionID),
		CustomerID:        profile.ID,
		RestrictionType:   model.NewCreditUsageCustomerRestrictionType,
		Reason:            model.CollectionsDefaultCustomerRestrictionReason,
		DefaultEpisodeID:  &episodeIDPtr,
		OpeningDecisionID: decision.ID,
		AppliedAt:         now,
		CreatedAt:         now,
		UpdatedAt:         now,
	})
	if err != nil {
		return openedEpisode{}, fmt.Errorf("%s: create customer restriction: %w", op, err)
	}

	caseRow, err := caseQ.Create(ctx, repo.CreateCollectionsCase{
		ID:                model.CollectionsCaseID(caseID),
		CustomerID:        profile.ID,
		DefaultEpisodeID:  episode.ID,
		OpeningDecisionID: decision.ID,
		CreatedAt:         now,
		UpdatedAt:         now,
	})
	if err != nil {
		return openedEpisode{}, fmt.Errorf("%s: create collections case: %w", op, err)
	}

	// Confirmed default-entry predicate may hold while payment settlement is
	// still unresolved. Cases open for human review, but payload must not assert
	// confirmed nonpayment when uncertainty is present.
	openedPayload, _ := json.Marshal(map[string]any{
		"customer_id":                   profile.ID.String(),
		"default_episode_id":            episode.ID.String(),
		"opening_decision_id":           decision.ID.String(),
		"trigger_count":                 len(triggers),
		"has_payment_uncertainty":       evaluation.HasPaymentUncertainty,
		"confirmed_default_evidence":    !evaluation.HasPaymentUncertainty,
		"awaiting_settlement_reconcile": evaluation.HasPaymentUncertainty,
	})

	_, err = caseQ.AppendEvent(ctx, repo.CreateCollectionsCaseEvent{
		ID:         model.CollectionsCaseEventID(eventID),
		CaseID:     caseRow.ID,
		EventType:  model.CaseOpenedCollectionsCaseEventType,
		DecisionID: &decision.ID,
		Payload:    openedPayload,
		OccurredAt: now,
		ActorType:  model.SystemDecisionActorType,
		ActorID:    nil,
		CreatedAt:  now,
	})
	if err != nil {
		return openedEpisode{}, fmt.Errorf("%s: append case opened event: %w", op, err)
	}

	if evaluation.HasPaymentUncertainty {
		if noteErr := uc.notePaymentUncertainty(
			ctx,
			caseQ,
			episode,
			uncertainInstallmentIDs(evaluation, factByID),
			now,
		); noteErr != nil {
			return openedEpisode{}, noteErr
		}
	}

	if err := uc.insertCollectionsAuditOutbox(
		ctx,
		outboxQ,
		"collections.default_episode.open",
		"default_episode",
		episode.ID.String(),
		decision.ID,
		profile.ID,
		now,
		map[string]any{
			"policy_id":      governing.ID(),
			"policy_version": governing.Version(),
			"reason_code":    model.CollectionsGracePeriodExceededDecisionReason,
			"case_id":        caseRow.ID.String(),
		},
	); err != nil {
		return openedEpisode{}, err
	}

	return openedEpisode{
		EpisodeID:         episode.ID,
		OpeningDecisionID: decision.ID,
	}, nil
}

func (uc *UseCase) recoverEpisode(
	ctx context.Context, tx repo.Tx,
	installmentQ repo.InstallmentQueryer,
	decisionQ repo.DecisionTxQueryer,
	episodeQ repo.DefaultEpisodeTxQueryer,
	restrictionQ repo.CustomerRestrictionTxQueryer,
	caseQ repo.CollectionsCaseTxQueryer,
	outboxQ repo.OutboxTxQueryer,
	profile model.CustomerProfile,
	episode model.DefaultEpisode,
	now time.Time,
) (recoveredEpisode, error) {
	const op = "collectionsuc.UseCase.recoverEpisode"

	opening, err := decisionQ.GetByID(ctx, episode.OpeningDecisionID)
	if err != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: opening decision: %w", op, err)
	}

	governing, err := uc.historicalPolicy(ctx, tx, opening.PolicyID, opening.PolicyVersion)
	if err != nil {
		return recoveredEpisode{}, err
	}

	eventID, err := uc.nextUUID()
	if err != nil {
		return recoveredEpisode{}, err
	}

	// Late FC delivery can correct the effective financial interpretation while
	// retaining the originally observed immutable Decision and episode evidence.
	triggers, err := episodeQ.ListTriggersByEpisodeID(ctx, episode.ID)
	if err != nil {
		return recoveredEpisode{}, err
	}

	correctedLateSettlement := len(triggers) > 0
	sources := make([]policymanagementuc.HistoricalEvidenceSource, 0, len(triggers)+1)
	sources = append(sources, policymanagementuc.HistoricalEvidenceSource{
		DecisionID: opening.ID, Ref: policy.Ref{ID: opening.PolicyID, Version: opening.PolicyVersion},
	})
	for _, trigger := range triggers {
		settled, loadErr := installmentQ.GetByID(ctx, trigger.InstallmentID)
		if loadErr != nil {
			return recoveredEpisode{}, loadErr
		}

		sources = append(sources, frozenCollectionsSource(settled))
		if settled.PaidAt == nil || settled.PaidAt.After(trigger.OverdueEligibleAt) {
			correctedLateSettlement = false
		}
	}

	priorDecisionID := episode.OpeningDecisionID
	// One recovery Decision chain per episode identity.
	idempotencyKey := "collections_default_recover:" + episode.ID.String()

	fingerprint, err := uc.recoverDecisionFingerprint(episode.ID, priorDecisionID, governing.ID(), governing.Version())
	if err != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: fingerprint recovery decision: %w", op, err)
	}

	decision, err := decisionQ.Create(
		ctx,
		model.RestrictionDecisionType,
		model.CustomerProfileDecisionTargetType,
		profile.ID.UUID(),
		model.UnrestrictedDecisionOutcome,
		[]string{model.CollectionsDueInstallmentsSettledDecisionReason},
		governing.ID(),
		governing.Version(),
		profile.Jurisdiction,
		model.SystemDecisionActorType,
		nil,
		&priorDecisionID,
		nil,
		nil,
		now,
		now,
		idempotencyKey,
		fingerprint,
	)
	if err != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: create recovery decision: %w", op, err)
	}

	if err := uc.managedRuntime.RecordHistoricalEvidence(ctx, tx, decision, policymanagementuc.HistoricalEvidence{
		Family: "collections", Sources: sources,
		Facts: map[string]any{"opening_decision_id": opening.ID, "corrected_late_settlement": correctedLateSettlement},
	}); err != nil {
		return recoveredEpisode{}, err
	}

	activeRestriction, err := restrictionQ.LockActiveByDefaultEpisodeID(
		ctx,
		profile.ID,
		episode.ID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return recoveredEpisode{}, cerr.InternalError(fmt.Errorf(
				"%s: expected active new_credit_usage restriction for episode %s is missing",
				op,
				episode.ID.String(),
			))
		}

		return recoveredEpisode{}, fmt.Errorf("%s: lock active restriction: %w", op, err)
	}

	if activeRestriction.OpeningDecisionID != episode.OpeningDecisionID ||
		activeRestriction.Reason != model.CollectionsDefaultCustomerRestrictionReason ||
		activeRestriction.DefaultEpisodeID == nil ||
		*activeRestriction.DefaultEpisodeID != episode.ID {
		return recoveredEpisode{}, cerr.InternalError(fmt.Errorf(
			"%s: active restriction %s is not linked to episode %s",
			op,
			activeRestriction.ID.String(),
			episode.ID.String(),
		))
	}

	_, releaseErr := restrictionQ.Release(
		ctx,
		activeRestriction.ID,
		decision.ID,
		now,
		now,
	)
	if releaseErr != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: release restriction: %w", op, releaseErr)
	}

	recovered, err := episodeQ.MarkRecovered(ctx, episode.ID, decision.ID, now, now)
	if err != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: mark episode recovered: %w", op, err)
	}

	caseRow, err := caseQ.GetByDefaultEpisodeID(ctx, episode.ID)
	if err != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: load collections case: %w", op, err)
	}

	recoveredPayload, _ := json.Marshal(map[string]any{
		"customer_id":                              profile.ID.String(),
		"default_episode_id":                       episode.ID.String(),
		"closing_decision_id":                      decision.ID.String(),
		"late_authoritative_settlement_correction": correctedLateSettlement,
	})
	_, err = caseQ.AppendEvent(ctx, repo.CreateCollectionsCaseEvent{
		ID:         model.CollectionsCaseEventID(eventID),
		CaseID:     caseRow.ID,
		EventType:  model.CustomerRecoveredCollectionsCaseEventType,
		DecisionID: &decision.ID,
		Payload:    recoveredPayload,
		OccurredAt: now,
		ActorType:  model.SystemDecisionActorType,
		CreatedAt:  now,
	})
	if err != nil {
		return recoveredEpisode{}, fmt.Errorf("%s: append recovered event: %w", op, err)
	}

	if err := uc.insertCollectionsAuditOutbox(
		ctx,
		outboxQ,
		"collections.default_episode.recover",
		"default_episode",
		episode.ID.String(),
		decision.ID,
		profile.ID,
		now,
		map[string]any{
			"policy_id":         governing.ID(),
			"policy_version":    governing.Version(),
			"reason_code":       model.CollectionsDueInstallmentsSettledDecisionReason,
			"case_id":           caseRow.ID.String(),
			"prior_decision_id": priorDecisionID.String(),
			"late_authoritative_settlement_correction": correctedLateSettlement,
		},
	); err != nil {
		return recoveredEpisode{}, err
	}

	closingID := decision.ID
	if recovered.ClosingDecisionID != nil {
		closingID = *recovered.ClosingDecisionID
	}

	return recoveredEpisode{ClosingDecisionID: closingID}, nil
}

func (uc *UseCase) notePaymentUncertainty(
	ctx context.Context,
	caseQ repo.CollectionsCaseTxQueryer,
	episode model.DefaultEpisode,
	uncertainIDs []model.InstallmentID,
	now time.Time,
) error {
	const op = "collectionsuc.UseCase.notePaymentUncertainty"

	caseRow, err := caseQ.GetByDefaultEpisodeID(ctx, episode.ID)
	if err != nil {
		return fmt.Errorf("%s: load collections case: %w", op, err)
	}

	stateKey := paymentUncertaintyStateKey(uncertainIDs)

	latest, latestErr := caseQ.LatestEventOfType(
		ctx,
		caseRow.ID,
		model.PaymentUncertaintyNotedCollectionsCaseEventType,
	)
	if latestErr == nil {
		var existing struct {
			UncertaintyStateKey string `json:"uncertainty_state_key"`
		}

		if json.Unmarshal(latest.Payload, &existing) == nil &&
			existing.UncertaintyStateKey == stateKey {
			return nil
		}
	} else if !cerr.IsCode(latestErr, cerr.CodeResourceNotFound) {
		return fmt.Errorf("%s: load latest uncertainty event: %w", op, latestErr)
	} else if len(uncertainIDs) == 0 {
		// No previous uncertainty and no current uncertainty is not a transition.
		return nil
	}

	// PostgreSQL timestamps have microsecond precision. Assessments serialize on
	// the customer lock, but a fixed clock or rapid retries can share an instant.
	// Keep the transition stream ordered even when the supplied clock repeats.
	now = now.UTC().Truncate(time.Microsecond)
	if latestErr == nil && !now.After(latest.OccurredAt) {
		now = latest.OccurredAt.Add(time.Microsecond)
	}

	installmentIDStrings := make([]string, 0, len(uncertainIDs))
	for _, id := range uncertainIDs {
		installmentIDStrings = append(installmentIDStrings, id.String())
	}

	payload, _ := json.Marshal(map[string]any{
		"customer_id":             episode.CustomerID.String(),
		"default_episode_id":      episode.ID.String(),
		"uncertainty_state_key":   stateKey,
		"has_payment_uncertainty": len(uncertainIDs) > 0,
		"uncertain_installments":  installmentIDStrings,
		"noted_at":                now.UTC().Format(time.RFC3339Nano),
	})

	eventID, idErr := uc.nextUUID()
	if idErr != nil {
		return idErr
	}

	_, err = caseQ.AppendEvent(ctx, repo.CreateCollectionsCaseEvent{
		ID:         model.CollectionsCaseEventID(eventID),
		CaseID:     caseRow.ID,
		EventType:  model.PaymentUncertaintyNotedCollectionsCaseEventType,
		OccurredAt: now,
		ActorType:  model.SystemDecisionActorType,
		Payload:    payload,
		CreatedAt:  now,
	})
	if err != nil {
		return fmt.Errorf("%s: append event: %w", op, err)
	}

	return nil
}

func (uc *UseCase) insertCollectionsAuditOutbox(
	ctx context.Context,
	outboxQ repo.OutboxTxQueryer,
	action string,
	resourceType string,
	resourceID string,
	decisionID model.DecisionID,
	customerID model.CustomerID,
	now time.Time,
	metadata map[string]any,
) error {
	const op = "collectionsuc.UseCase.insertCollectionsAuditOutbox"

	eventID := uc.idGenerator.Generate()
	correlationID, traceID, err := audit.EnvelopeIDsFromContext(ctx)
	if err != nil {
		// Scheduled assessment has no inbound request envelope; reuse eventID.
		correlationID = eventID
		traceID = eventID
	}

	service := audit.ProducerName
	event := audit.NewEvent(
		eventID,
		correlationID,
		nil,
		traceID,
		now,
		audit.EventData{
			Actor: audit.Actor{
				Type:    audit.SystemActorType,
				Service: &service,
			},
			Action: action,
			Resource: audit.Resource{
				Type: resourceType,
				ID:   resourceID,
			},
			Outcome: audit.SucceededOutcome,
			Metadata: mergeMetadata(metadata, map[string]any{
				"decision_id": decisionID.String(),
				"customer_id": customerID.String(),
			}),
		},
	)
	if err := audit.ValidateEvent(event); err != nil {
		return fmt.Errorf("%s: validate audit event: %w", op, err)
	}

	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("%s: marshal audit event: %w", op, err)
	}

	aggregateType := resourceType
	_, err = outboxQ.Create(ctx, repo.CreateOutboxMessage{
		Destination:   uc.auditDestination,
		MessageKey:    decisionID.String(),
		EventType:     audit.EventType,
		AggregateType: &aggregateType,
		Payload:       payload,
		CreatedAt:     now,
	})
	if err != nil {
		return fmt.Errorf("%s: insert audit outbox: %w", op, err)
	}

	return nil
}

func mergeMetadata(parts ...map[string]any) map[string]any {
	out := make(map[string]any)
	for _, part := range parts {
		for key, value := range part {
			out[key] = value
		}
	}

	return out
}

func frozenCollectionsSource(row model.Installment) policymanagementuc.HistoricalEvidenceSource {
	return policymanagementuc.HistoricalEvidenceSource{
		DecisionID: row.DecisionID,
		Ref:        policy.Ref{ID: row.CollectionsPolicyID, Version: row.CollectionsPolicyVersion},
	}
}

// historicalPolicy keeps collection evidence tied to the originated obligation.
func (uc *UseCase) historicalPolicy(ctx context.Context, tx repo.Tx, id, version string) (collections.Policy, error) {
	return uc.managedRuntime.HistoricalCollections(
		ctx,
		tx,
		uc.policies,
		id,
		version,
		uc.clock.BusinessLocation(),
	)
}
