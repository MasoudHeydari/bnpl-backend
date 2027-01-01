package agreementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// EnsureOnboardingMasterInput identifies one exact sealed application. The
// template is selected by BNPL's active template configuration, not the caller.
type EnsureOnboardingMasterInput struct {
	MerchantID    model.ExternalMerchantID
	DraftID       model.MerchantOnboardingDraftID
	DraftRevision int64
	Fence         repo.OnboardingApplicationFence `json:"-"`
}

type onboardingMasterState struct {
	profile  model.MerchantProfile
	current  *model.Agreement
	template string
}

// EnsureOnboardingMaster is the internal applicant-scoped issuance step. It
// creates or resumes a genuine PDF pending acceptance using the same legal
// generation source and transaction boundaries as operator issuance. It does
// not acknowledge, activate, or grant financial authority. A valid existing
// Merchant-wide document is reused across applications.
func (a *MerchantAccess) EnsureOnboardingMaster(
	ctx context.Context,
	drafts repo.MerchantOnboardingDraft,
	input EnsureOnboardingMasterInput,
) (Output, error) {
	const op = "agreementuc.MerchantAccess.EnsureOnboardingMaster"

	if err := authorizeMerchantWorkspace(ctx, input.MerchantID, permission.MerchantParticipationsSubmitMerchant); err != nil {
		return Output{}, err
	}

	auth, _ := permission.FromContext(ctx)
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		return Output{}, cerr.Forbidden(fmt.Errorf("%s: verified tenant and context are required", op))
	}

	if input.MerchantID.IsZero() || input.DraftID.IsZero() || input.DraftRevision < 1 {
		return Output{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	if drafts == nil {
		return Output{}, fmt.Errorf("%s: onboarding draft repository required", op)
	}

	state, err := a.readOnboardingMaster(ctx, drafts, input)
	if err != nil {
		return Output{}, err
	}

	command := automaticMasterCommandID(state.profile.ID)
	actor := auth.SubjectID
	generation := GenerateMerchantMasterInput{
		CommandID: command, MerchantID: input.MerchantID, DraftID: input.DraftID,
		DraftRevision: input.DraftRevision, TemplateCode: state.template,
	}
	if state.current != nil {
		if state.current.Status != model.DraftAgreementStatus {
			err = a.verifyReusableOnboardingAgreement(ctx, *state.current)
			if err != nil {
				return Output{}, err
			}

			return Output{Agreement: *state.current, Replayed: true}, nil
		}

		// Resume only our own original system reservation, with its exact
		// immutable provenance and original creator. Never impersonate the
		// operator of an unrelated manual generation command.
		var source masterIssuanceTerms
		if state.current.GenerationCommandID == nil || *state.current.GenerationCommandID != command ||
			state.current.CreatedBy.IsZero() || json.Unmarshal(state.current.TermsSnapshot, &source) != nil ||
			source.Schema != model.AgreementSnapshotVersion || source.DraftID.IsZero() || source.DraftRevision < 1 {
			return Output{}, cerr.Conflict(fmt.Errorf("%s: existing Master reservation requires its original issuance workflow", op))
		}

		generation.DraftID = source.DraftID
		generation.DraftRevision = source.DraftRevision
		actor = state.current.CreatedBy
	}

	fingerprint, err := commandreceipt.Fingerprint(struct {
		Operation string
		Input     GenerateMerchantMasterInput
		Profile   model.MerchantProfileID
		Creator   model.SubjectID
	}{"merchant.onboarding.master.issue.system.v1", generation, state.profile.ID, actor})
	if err != nil {
		return Output{}, fmt.Errorf("%s: bind automated issuance command: %w", op, err)
	}

	in := normalizeGeneration(GenerateInput{
		CommandID: generation.CommandID, TemplateCode: generation.TemplateCode,
		AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &state.profile.ID,
		RequiredAcceptanceCount: 1, Actor: actor,
	})
	return a.uc.generateReservedAgreement(ctx, in, fingerprint, &masterIssuance{input: generation, drafts: drafts, fence: input.Fence})
}

func automaticMasterCommandID(profile model.MerchantProfileID) uuid.UUID {
	return uuid.NewSHA1(profile.UUID(), []byte("bnpl:merchant:onboarding:initial-master:v1"))
}

func (a *MerchantAccess) readOnboardingMaster(
	ctx context.Context,
	drafts repo.MerchantOnboardingDraft,
	input EnsureOnboardingMasterInput,
) (onboardingMasterState, error) {
	const op = "agreementuc.MerchantAccess.readOnboardingMaster"

	var out onboardingMasterState
	err := a.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		draftsQ := drafts.Conn(conn)
		draft, err := draftsQ.GetByID(ctx, input.MerchantID, input.DraftID)
		if err != nil {
			return err
		}

		if draft.ID != input.DraftID || draft.ExternalMerchant != input.MerchantID || draft.Revision != input.DraftRevision ||
			draft.SealedAt == nil || draft.SealedAt.IsZero() || draft.Submission == nil || draft.Selection == nil ||
			draft.Submission.DraftID != draft.ID || draft.Submission.Merchant != draft.ExternalMerchant ||
			draft.Submission.Revision != draft.Revision || draft.Submission.Schema != model.MerchantOnboardingSubmissionSchema ||
			draft.Submission.Channel.ValidateBinding(input.MerchantID, draft.Selection.ID) != nil {
			return cerr.Conflict(model.ErrOnboardingDraftChanged)
		}

		profilesQ := a.merchantProfile.Conn(conn)
		profile, err := profilesQ.GetByMerchantID(ctx, input.MerchantID)
		if err != nil {
			return err
		}

		if profile.ID.IsZero() || profile.ExternalMerchantID != input.MerchantID ||
			!profile.Status.IsValid() || profile.Status.IsTerminal() || profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
			return cerr.Conflict(fmt.Errorf("%s: Merchant is unavailable for onboarding", op))
		}

		out.profile = profile
		agreementsQ := a.uc.agreements.Conn(conn)
		agreements, err := agreementsQ.List(ctx, repo.AgreementListFilter{
			AgreementType: model.MerchantMasterAgreementType, MerchantProfileID: &profile.ID,
		})
		if err != nil {
			return err
		}

		current, err := selectOnboardingMaster(agreements, profile.ID, a.uc.clock.Now().UTC())
		if err != nil {
			return err
		}

		out.current = current
		if current != nil {
			if current.Status == model.DraftAgreementStatus {
				template, err := agreementsQ.GetTemplateByID(ctx, current.TemplateID)
				if err != nil {
					return err
				}

				out.template = template.Code
			}

			return nil
		}

		templates, err := agreementsQ.ListTemplates(ctx, repo.AgreementTemplateListFilter{
			AgreementType: model.MerchantMasterAgreementType, Status: model.ActiveAgreementTemplateStatus,
		})
		if err != nil {
			return err
		}

		if len(templates) != 1 || templates[0].CurrentVersion <= 0 || strings.TrimSpace(templates[0].Code) == "" {
			return cerr.Conflict(fmt.Errorf("%s: exactly one active Master template is required", op))
		}

		out.template = templates[0].Code
		return nil
	})
	return out, err
}

func selectOnboardingMaster(agreements []model.Agreement, profile model.MerchantProfileID, now time.Time) (*model.Agreement, error) {
	const op = "agreementuc.selectOnboardingMaster"

	var active, unresolved *model.Agreement
	for _, agreement := range agreements {
		if agreement.AgreementType != model.MerchantMasterAgreementType || agreement.MerchantProfileID == nil ||
			*agreement.MerchantProfileID != profile || agreement.AcceptancePointID != nil {
			return nil, cerr.Conflict(fmt.Errorf("%s: invalid Master scope", op))
		}

		if agreement.GoverningSince != nil && agreement.IsEffectiveAt(now) {
			if active != nil {
				return nil, cerr.Conflict(fmt.Errorf("%s: ambiguous effective Master", op))
			}

			value := agreement
			active = &value
			continue
		}

		if agreement.SupersededAt == nil && (agreement.Status == model.PendingAcceptanceAgreementStatus || agreement.Status == model.DraftAgreementStatus) {
			if unresolved != nil {
				return nil, cerr.Conflict(fmt.Errorf("%s: ambiguous unresolved Master", op))
			}

			value := agreement
			unresolved = &value
		}
	}

	if active != nil {
		return active, nil
	}

	if unresolved != nil {
		return unresolved, nil
	}

	// A historical governing head must be replaced through an explicit legal
	// renewal or amendment, never by creating another initial Master.
	for _, agreement := range agreements {
		if agreement.GoverningSince != nil && agreement.SupersededAt == nil {
			return nil, cerr.Conflict(fmt.Errorf("%s: Master requires a legal successor", op))
		}
	}

	return nil, nil
}

func (a *MerchantAccess) verifyReusableOnboardingAgreement(ctx context.Context, agreement model.Agreement) error {
	const op = "agreementuc.MerchantAccess.verifyReusableOnboardingAgreement"

	if agreement.MerchantProfileID == nil || agreement.DocumentStorageKey == "" || agreement.DocumentSHA256 == "" ||
		(agreement.ValidTo != nil && !a.uc.clock.Now().UTC().Before(*agreement.ValidTo)) {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	if _, err := a.uc.readIssuedDocument(ctx, op, agreement); err != nil {
		return err
	}

	var party model.AgreementPartySnapshot
	if json.Unmarshal(agreement.PartySnapshot, &party) != nil || party.Validate() != nil {
		return cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	_, err := a.uc.generationSource.RevalidateMerchantLegalEvidence(ctx, GenerateInput{
		AgreementType: agreement.AgreementType, MerchantProfileID: agreement.MerchantProfileID,
	}, party)
	return err
}
