package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestOnboardingContinuationRequiresPositiveStaleEvidence(t *testing.T) {
	t.Parallel()
	missing := cerr.ResourceNotFound(errors.New("exact scoped row missing"))
	conflict := cerr.Conflict(errors.New("unspecified conflict"))
	transient := cerr.Conflict(cerr.MarkRetryableConflict(errors.New("transaction aborted")))
	unavailable := cerr.ServiceUnavailable(errors.New("connection lost"))
	for _, tc := range []struct {
		name  string
		err   error
		stale bool
	}{
		{name: "exact_missing", err: missing, stale: true},
		{name: "wrapped_missing", err: fmt.Errorf("lookup: %w", missing), stale: true},
		{name: "single_join_missing", err: errors.Join(nil, missing), stale: true},
		{name: "generic_conflict", err: conflict},
		{name: "transient_conflict", err: transient},
		{name: "wrapped_transient", err: fmt.Errorf("lookup: %w", transient)},
		{name: "joined_missing_conflict", err: errors.Join(missing, conflict)},
		{name: "joined_conflict_missing", err: errors.Join(conflict, missing)},
		{name: "joined_missing_transient", err: errors.Join(missing, transient)},
		{name: "nested_missing_unavailable", err: cerr.ResourceNotFound(unavailable)},
		{name: "lock_timeout", err: unavailable},
		{name: "context_canceled", err: context.Canceled},
		{name: "deadline", err: cerr.InternalError(context.DeadlineExceeded)},
		{name: "joined_missing_cancel", err: errors.Join(missing, context.Canceled)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			job, tx, claim := continuationResolutionHarness(t, nil)
			agreements := mock.NewAgreement(t)
			q := mock.NewAgreementTxQueryer(t)
			agreements.EXPECT().Tx(tx).Return(q).Once()
			q.EXPECT().GetByID(testifymock.Anything, claim.AgreementID).Return(model.Agreement{}, tc.err).Once()
			job.sources.Agreements = agreements
			wait, err := job.resume(t.Context(), claim, unexpectedOnboardingResume(t))
			require.ErrorIs(t, err, tc.err)
			want := repo.OnboardingContinuationReady
			if tc.stale {
				want = repo.OnboardingContinuationStale
			}

			require.Equal(t, want, onboardingContinuationDisposition(wait, err))
		})
	}
}

func TestOnboardingContinuationStaleProofRequiresCommittedRead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		missing   bool
		commitErr error
	}{
		{name: "ownership_mismatch"},
		{name: "ownership_mismatch_commit_failed", commitErr: cerr.Conflict(cerr.MarkRetryableConflict(errors.New("commit rejected")))},
		{name: "missing_commit_failed", missing: true, commitErr: cerr.ServiceUnavailable(errors.New("commit connection lost"))},
		{name: "missing_read_committed", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			job, tx, claim := continuationResolutionHarness(t, tc.commitErr)
			agreements := mock.NewAgreement(t)
			q := mock.NewAgreementTxQueryer(t)
			agreements.EXPECT().Tx(tx).Return(q).Once()
			wrongOwner := model.MerchantProfileID{9}
			agreement := model.Agreement{ID: claim.AgreementID, MerchantProfileID: &wrongOwner, AgreementType: model.MerchantMasterAgreementType}
			var lookupErr error
			if tc.missing {
				lookupErr = cerr.ResourceNotFound(errors.New("exact agreement missing"))
			}

			q.EXPECT().GetByID(testifymock.Anything, claim.AgreementID).Return(agreement, lookupErr).Once()
			job.sources.Agreements = agreements
			wait, err := job.resume(t.Context(), claim, unexpectedOnboardingResume(t))
			if tc.commitErr != nil {
				require.ErrorIs(t, err, tc.commitErr)
				require.Equal(t, repo.OnboardingContinuationReady, onboardingContinuationDisposition(wait, err))
				return
			}

			require.Error(t, err)
			require.Equal(t, repo.OnboardingContinuationStale, onboardingContinuationDisposition(wait, err))
		})
	}
}

func TestOnboardingContinuationRejectsExactDomainMismatch(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"consent", "draft_revision", "point_channel"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			job, tx, claim := continuationResolutionHarness(t, nil)
			agreements, agreementQ := mock.NewAgreement(t), mock.NewAgreementTxQueryer(t)
			agreements.EXPECT().Tx(tx).Return(agreementQ).Once()
			job.sources.Agreements = agreements
			profileID := claim.MerchantProfileID
			pointID := model.MerchantAcceptancePointID{4}
			masterID := model.AgreementID{5}
			originRevision := int64(2)
			agreement := model.Agreement{ID: claim.AgreementID, MerchantProfileID: &profileID,
				AgreementType: model.AcceptancePointCommercialAnnexAgreementType, AcceptancePointID: &pointID, MasterAgreementID: &masterID,
				OnboardingOriginDraftID: &claim.DraftID, OnboardingOriginDraftRevision: &originRevision}
			agreementQ.EXPECT().GetByID(testifymock.Anything, claim.AgreementID).Return(agreement, nil).Once()
			consent := model.MerchantOnboardingConsent{CommandID: claim.ConsentCommandID, MerchantProfileID: profileID}
			if phase == "consent" {
				consent.CommandID = uuid.New()
			}

			agreementQ.EXPECT().GetMerchantOnboardingConsent(testifymock.Anything, agreement.ID).Return(consent, nil).Once()
			if phase != "consent" {
				profiles, profileQ := mock.NewMerchantProfile(t), mock.NewMerchantProfileTxQueryer(t)
				profiles.EXPECT().Tx(tx).Return(profileQ).Once()
				job.sources.Profiles = profiles
				owner := model.ExternalMerchantID{6}
				profileQ.EXPECT().GetByID(testifymock.Anything, profileID).Return(model.MerchantProfile{ID: profileID, ExternalMerchantID: owner}, nil).Once()
				drafts, draftQ := mock.NewMerchantOnboardingDraft(t), mock.NewMerchantOnboardingDraftWriter(t)
				drafts.EXPECT().Tx(tx).Return(draftQ).Once()
				job.sources.Drafts = drafts
				at := time.Unix(100, 0)
				draft := model.MerchantOnboardingDraft{ID: claim.DraftID, ExternalMerchant: owner, Revision: 2, SealedAt: &at,
					Submission: &model.MerchantOnboardingSubmissionSnapshot{DraftID: claim.DraftID, Revision: 2, Channel: model.SalesChannelSnapshot{ID: "channel-a"}}}
				if phase == "draft_revision" {
					draft.Submission.Revision = 1
				}

				draftQ.EXPECT().GetByID(testifymock.Anything, owner, claim.DraftID).Return(draft, nil).Once()
				if phase == "point_channel" {
					points, pointQ := mock.NewMerchantAcceptancePoint(t), mock.NewMerchantAcceptancePointTxQueryer(t)
					points.EXPECT().Tx(tx).Return(pointQ).Once()
					job.sources.Points = points
					pointQ.EXPECT().GetByID(testifymock.Anything, profileID, pointID).Return(model.MerchantAcceptancePoint{ID: pointID, MerchantProfileID: profileID, SalesChannel: model.SalesChannelSnapshot{ID: "channel-b"}}, nil).Once()
				}
			}

			wait, err := job.resume(t.Context(), claim, unexpectedOnboardingResume(t))
			require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
			require.Equal(t, repo.OnboardingContinuationStale, onboardingContinuationDisposition(wait, err))
		})
	}
}

func continuationResolutionHarness(t *testing.T, commitErr error) (*OnboardingContinuationJob, repo.Tx, repo.OnboardingContinuationClaim) {
	t.Helper()
	pool, conn, tx := mock.NewPool(t), mock.NewConn(t), mock.NewTx(t)
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
		return handler(ctx, conn)
	}).Once()
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
		err := handler(ctx, tx)
		if err != nil {
			return err
		}

		return commitErr
	}).Once()
	claim := repo.OnboardingContinuationClaim{DraftID: model.MerchantOnboardingDraftID{1}, ConsentCommandID: uuid.New(), AgreementID: model.AgreementID{2}, MerchantProfileID: model.MerchantProfileID{3}}
	return &OnboardingContinuationJob{pool: pool}, tx, claim
}

func unexpectedOnboardingResume(t *testing.T) func(context.Context, OnboardingContinuationWork) (string, error) {
	t.Helper()
	return func(context.Context, OnboardingContinuationWork) (string, error) {
		t.Fatal("unresolved authority must not enter any onboarding stage")
		return "", nil
	}
}

func TestOnboardingOutcomeClassificationPreservesTransientEvidence(t *testing.T) {
	t.Parallel()
	transient := cerr.Conflict(cerr.MarkRetryableConflict(errors.New("serialization failure")))
	domain := cerr.Conflict(model.ErrPointTermsConsentRequired)
	for _, tc := range []struct {
		name   string
		cause  error
		status model.OnboardingReviewStatus
		reason string
	}{
		{"domain_conflict", domain, model.RequiredOnboardingReviewStatus, string(cerr.CodeConflict)},
		{"transient_conflict", transient, model.RetryableOnboardingReviewStatus, string(cerr.CodeConflict)},
		{"wrapped_transient", fmt.Errorf("stage: %w", transient), model.RetryableOnboardingReviewStatus, string(cerr.CodeConflict)},
		{"joined_domain_transient", errors.Join(domain, transient), model.RetryableOnboardingReviewStatus, string(cerr.CodeConflict)},
		{"joined_transient_domain", errors.Join(transient, domain), model.RetryableOnboardingReviewStatus, string(cerr.CodeConflict)},
		{"wrapped_deadline", cerr.InternalError(context.DeadlineExceeded), model.RetryableOnboardingReviewStatus, "ATTEMPT_INTERRUPTED"},
		{"joined_cancel", errors.Join(domain, context.Canceled), model.RetryableOnboardingReviewStatus, "ATTEMPT_INTERRUPTED"},
		{"connection_unavailable", cerr.ServiceUnavailable(errors.New("connection lost")), model.RetryableOnboardingReviewStatus, string(cerr.CodeServiceUnavailable)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, reason := onboardingOutcomeClassification(tc.cause)
			require.Equal(t, tc.status, status)
			require.Equal(t, tc.reason, reason)
		})
	}
}
