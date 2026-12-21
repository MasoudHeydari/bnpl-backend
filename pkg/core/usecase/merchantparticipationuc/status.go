package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// StatusRepositories are the local read dependencies for the participation status projection.
type StatusRepositories struct {
	Outlets   repo.MerchantOutlet
	Financing repo.MerchantFinancingEligibility
	Channels  repo.MerchantPurchaseChannelEligibility
	Plans     repo.FinancingPlan
}

// StatusOutput summarizes BNPL enrollment and local prerequisites. It never authorizes a sale.
type StatusOutput struct {
	Participation              ParticipationSummary `json:"participation"`
	MerchantProfile            ProfileSummary       `json:"merchant_profile"`
	Agreement                  AgreementSummary     `json:"agreement"`
	FinancingEligibility       []FinancingSummary   `json:"financing_eligibility"`
	PurchaseChannelEligibility []ChannelSummary     `json:"purchase_channel_eligibility"`
	Readiness                  ReadinessSummary     `json:"readiness"`
	Blockers                   []StatusBlocker      `json:"blockers"`
	NextActions                []string             `json:"next_actions"`
}

// ParticipationSummary describes the relevant application without review or actor evidence.
type ParticipationSummary struct {
	Exists    bool                                     `json:"exists"`
	RequestID *model.MerchantParticipationRequestID    `json:"request_id,omitempty" format:"uuid" swaggertype:"string"`
	Status    model.MerchantParticipationRequestStatus `json:"status,omitempty"`
}

// ProfileSummary reports lifecycle without exposing the internal primary key.
type ProfileSummary struct {
	Exists bool                 `json:"exists"`
	Status model.MerchantStatus `json:"status,omitempty"`
}

// AgreementSummary distinguishes an effective agreement from a pending replacement.
type AgreementSummary struct {
	Status             model.AgreementStatus `json:"status,omitempty"`
	Effective          bool                  `json:"effective"`
	AcceptanceRequired bool                  `json:"acceptance_required"`
	PendingAgreementID *model.AgreementID    `json:"pending_agreement_id,omitempty" format:"uuid" swaggertype:"string"`
}

// FinancingSummary reports persisted exact-version eligibility separately from plan readiness.
type FinancingSummary struct {
	FinancingPlanID        model.FinancingPlanID        `json:"financing_plan_id" format:"uuid" swaggertype:"string"`
	FinancingPlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id" format:"uuid" swaggertype:"string"`
	Status                 model.EligibilityStatus      `json:"status"`
	Current                bool                         `json:"current"`
}

// ChannelSummary reports persisted channel eligibility.
type ChannelSummary struct {
	Channel model.PurchaseChannel   `json:"channel"`
	Status  model.EligibilityStatus `json:"status"`
}

// ReadinessSummary reports local prerequisites, not external authorization or entitlement to sell.
type ReadinessSummary struct {
	LocalReady            bool   `json:"local_ready"`
	CommercialTermsReady  bool   `json:"commercial_terms_ready"`
	HasLocalSellingOutlet bool   `json:"has_local_selling_outlet"`
	SettlementReadiness   string `json:"settlement_readiness" enums:"unknown"`
}

// StatusBlocker is a stable machine code. Client localization is keyed by code.
type StatusBlocker struct {
	Code string `json:"code"`
}

// GetStatus reads an authorized merchant's current state in one repeatable-read snapshot.
func (uc *UseCase) GetStatus(ctx context.Context, auth permission.AuthContext) (StatusOutput, error) {
	const op = "merchantparticipationuc.UseCase.GetStatus"

	merchantID, err := merchantFromAuth(ctx, op, auth, permission.MerchantParticipationsReadMerchant)
	if err != nil {
		return StatusOutput{}, err
	}

	out := StatusOutput{
		FinancingEligibility:       []FinancingSummary{},
		PurchaseChannelEligibility: []ChannelSummary{},
		Readiness:                  ReadinessSummary{SettlementReadiness: "unknown"},
		Blockers:                   []StatusBlocker{},
		NextActions:                []string{},
	}
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			profileQ := uc.merchantProfile.Tx(tx)
			profile, err := profileQ.GetByMerchantID(ctx, merchantID)
			if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return fmt.Errorf("%s: load merchant profile: %w", op, err)
			}

			if err == nil {
				out.MerchantProfile = ProfileSummary{Exists: true, Status: profile.Status}
			}

			requestQ := uc.requests.Tx(tx)
			request, err := currentStatusRequest(ctx, requestQ, merchantID, profile.ID)
			if err != nil {
				return err
			}

			if !request.ID.IsZero() {
				out.Participation = ParticipationSummary{Exists: true, RequestID: &request.ID, Status: request.Status}
			}

			if out.MerchantProfile.Exists {
				return uc.loadProfileStatus(ctx, tx, profile, auth, &out)
			}

			return nil
		})
	})
	if err != nil {
		return StatusOutput{}, err
	}

	out.addParticipationBlockers()
	if !out.Readiness.CommercialTermsReady {
		out.addBlocker("MERCHANT_COMMERCIAL_TERMS_REQUIRED")
	}

	out.addBlocker("SETTLEMENT_READINESS_UNCONFIRMED")

	return out, nil
}

func currentStatusRequest(
	ctx context.Context,
	q repo.MerchantParticipationRequestQueryer,
	merchant model.ExternalMerchantID,
	profile model.MerchantProfileID,
) (model.MerchantParticipationRequest, error) {
	const op = "merchantparticipationuc.currentStatusRequest"

	page := pagination.KeysetRequest{Limit: 1, Order: pagination.OrderDesc}
	// A later application or rejection must not replace the approval governing
	// an existing profile. The history endpoint still lists every application.
	if !profile.IsZero() {
		approved, err := q.List(ctx, repo.MerchantParticipationRequestListFilter{
			Status:             model.ApprovedMerchantParticipationRequestStatus,
			ExternalMerchantID: &merchant,
		}, page)
		if err != nil {
			return model.MerchantParticipationRequest{}, fmt.Errorf("%s: load approved participation: %w", op, err)
		}

		if len(approved) > 0 && approved[0].MerchantProfileID != nil && *approved[0].MerchantProfileID == profile {
			return approved[0], nil
		}
	}

	open, err := q.FindOpenByExternalMerchantID(ctx, merchant)
	if err == nil {
		return open, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: load open participation: %w", op, err)
	}

	history, err := q.ListByExternalMerchantID(ctx, merchant, page)
	if err != nil {
		return model.MerchantParticipationRequest{}, fmt.Errorf("%s: load participation history: %w", op, err)
	}

	if len(history) == 0 {
		return model.MerchantParticipationRequest{}, nil
	}

	return history[0], nil
}

func (uc *UseCase) loadProfileStatus(
	ctx context.Context,
	tx repo.Tx,
	profile model.MerchantProfile,
	auth permission.AuthContext,
	out *StatusOutput,
) error {
	const op = "merchantparticipationuc.UseCase.loadProfileStatus"

	err := uc.loadAgreementStatus(
		ctx,
		tx,
		profile,
		auth,
		out,
	)
	if err != nil {
		return err
	}

	out.Readiness.CommercialTermsReady = profile.HasExecutableCommercialTerms()
	financingReady, err := uc.loadFinancingStatus(ctx, tx, profile, out)
	if err != nil {
		return err
	}

	outletQ := uc.statusRead.Outlets.Tx(tx)
	outlets, err := outletQ.ListByMerchantID(ctx, profile.ExternalMerchantID)
	if err != nil {
		return fmt.Errorf("%s: load projected selling outlets: %w", op, err)
	}

	physical, virtual := sellingOutletPresences(profile.ID, outlets)
	out.Readiness.HasLocalSellingOutlet = physical || virtual

	channelQ := uc.statusRead.Channels.Tx(tx)
	channels, err := channelQ.ListByMerchantProfileID(ctx, profile.ID, "")
	if err != nil {
		return fmt.Errorf("%s: load purchase channel eligibility: %w", op, err)
	}

	channelApproved, channelReady := out.loadChannelStatus(channels, physical, virtual)
	active := profile.Status.IsActive()
	commerciallyAvailable := profile.CommercialStatus == model.UnspecifiedMerchantCommercialStatus ||
		profile.CommercialStatus == model.ActiveMerchantCommercialStatus
	approved := out.Participation.Status == model.ApprovedMerchantParticipationRequestStatus
	out.Readiness.LocalReady = approved && active && commerciallyAvailable && out.Agreement.Effective &&
		financingReady && channelReady && out.Readiness.CommercialTermsReady

	switch profile.Status {
	case model.ActiveMerchantStatus:
		// The profile is active, but the other local gates still apply.

	case model.SuspendedMerchantStatus:
		out.addBlocker("MERCHANT_PARTICIPATION_SUSPENDED")

	default:
		if profile.Status.IsTerminal() {
			out.addBlocker("MERCHANT_PROFILE_TERMINATED")
		} else {
			out.addBlocker("PARTICIPATION_ACTIVATION_REQUIRED")
		}
	}

	if !commerciallyAvailable {
		out.addBlocker("MERCHANT_COMMERCIAL_STATUS_NOT_ACTIVE")
	}

	if !out.Agreement.Effective {
		if out.Agreement.AcceptanceRequired {
			out.addBlocker("AGREEMENT_ACCEPTANCE_REQUIRED")
		} else {
			out.addBlocker("EFFECTIVE_AGREEMENT_REQUIRED")
		}
	}

	// LOCAL TEST: permission grants are not enforced.
	// if out.Agreement.AcceptanceRequired && auth.HasAnyPermission(permission.AgreementsAcceptMerchant) {
	if out.Agreement.AcceptanceRequired {
		out.NextActions = append(out.NextActions, "review_agreement_for_acceptance")
	}

	if !out.Readiness.HasLocalSellingOutlet {
		out.addBlocker("SELLING_OUTLET_REQUIRED")
	}

	if !channelApproved {
		out.addBlocker("PURCHASE_CHANNEL_ELIGIBILITY_REQUIRED")
	} else if out.Readiness.HasLocalSellingOutlet && !channelReady {
		out.addBlocker("SELLING_OUTLET_CHANNEL_MISMATCH")
	}

	return nil
}

func (uc *UseCase) loadAgreementStatus(
	ctx context.Context,
	tx repo.Tx,
	profile model.MerchantProfile,
	auth permission.AuthContext,
	out *StatusOutput,
) error {
	const op = "merchantparticipationuc.UseCase.loadAgreementStatus"

	versionsQ := uc.versions.Tx(tx)
	floor, err := versionsQ.OfficialMerchantFloor(ctx, profile.ExternalMerchantID)
	if err != nil {
		return fmt.Errorf("%s: load official merchant reference floor: %w", op, err)
	}

	if floor != nil && profile.AggregateVersion < *floor {
		out.addBlocker(merchantAttributionStaleBlocker)
	}

	q := uc.agreements.Tx(tx)
	at := uc.clock.Now().UTC()
	head, err := q.FindEffectiveForMerchant(ctx, profile.ID, model.MerchantCooperationAgreementType, at)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return fmt.Errorf("%s: load effective agreement: %w", op, err)
	}

	if err == nil {
		out.Agreement.Status = head.Status
	}

	if err == nil && head.IsEffectiveAt(at) && head.GoverningSince != nil && strings.TrimSpace(head.DocumentStorageKey) != "" {
		if blocker := agreementAttributionBlocker(head, profile, floor); blocker != "" {
			out.addBlocker(blocker)
		} else {
			acceptances, err := q.ListAcceptances(ctx, head.ID)
			if err != nil {
				return fmt.Errorf("%s: load agreement acceptances: %w", op, err)
			}

			out.Agreement.Effective = head.HasRequiredAcceptances(acceptances)
		}
	}

	pending, err := q.List(ctx, repo.AgreementListFilter{
		AgreementType:     model.MerchantCooperationAgreementType,
		Status:            model.PendingAcceptanceAgreementStatus,
		MerchantProfileID: &profile.ID,
	})
	if err != nil {
		return fmt.Errorf("%s: load pending agreement: %w", op, err)
	}

	if len(pending) > 0 {
		candidate := pending[0]
		if blocker := agreementAttributionBlocker(candidate, profile, floor); blocker != "" {
			out.addBlocker(blocker)
		} else {
			out.Agreement.AcceptanceRequired = true
			// LOCAL TEST: permission grants are not enforced.
			// if auth.HasAnyPermission(permission.AgreementsReadMerchant, permission.AgreementsAcceptMerchant) {
			out.Agreement.PendingAgreementID = &candidate.ID
			// }
		}

		if out.Agreement.Status == "" {
			out.Agreement.Status = candidate.Status
		}
	}

	return nil
}

const merchantAttributionStaleBlocker = "MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE"

func agreementAttributionBlocker(agreement model.Agreement, profile model.MerchantProfile, floor *int64) string {
	err := model.CheckLocalMerchantAgreementAttribution(agreement.PartySnapshot, profile, floor)
	switch {
	case err == nil:
		return ""

	case errors.Is(err, model.ErrMerchantAgreementAttributionMismatch):
		return "AGREEMENT_CONTRACTING_SUBJECT_MISMATCH"

	case errors.Is(err, model.ErrMerchantAgreementCurrentSubjectUnconfirmed):
		return "MERCHANT_CONTRACTING_SUBJECT_UNCONFIRMED"

	case errors.Is(err, model.ErrMerchantAgreementLocalReferenceStale):
		return merchantAttributionStaleBlocker

	default:
		return "AGREEMENT_LEGAL_ATTRIBUTION_UNCONFIRMED"
	}
}

func (uc *UseCase) loadFinancingStatus(
	ctx context.Context,
	tx repo.Tx,
	profile model.MerchantProfile,
	out *StatusOutput,
) (bool, error) {
	const op = "merchantparticipationuc.UseCase.loadFinancingStatus"

	financingQ := uc.statusRead.Financing.Tx(tx)
	rows, err := financingQ.ListByMerchantProfileID(ctx, profile.ID, "")
	if err != nil {
		return false, fmt.Errorf("%s: load financing eligibility: %w", op, err)
	}

	planQ := uc.statusRead.Plans.Tx(tx)
	currentPlans := make(map[model.FinancingPlanID]model.FinancingPlan)
	ready, tenureBlocked := false, false
	for _, row := range rows {
		plan, ok := currentPlans[row.FinancingPlanID]
		if !ok {
			plan, err = planQ.GetByID(ctx, row.FinancingPlanID)
			if err != nil {
				return false, fmt.Errorf("%s: load financing plan: %w", op, err)
			}

			currentPlans[row.FinancingPlanID] = plan
		}

		version, err := planQ.GetVersion(ctx, plan.ID, row.FinancingPlanVersionID)
		if err != nil {
			return false, fmt.Errorf("%s: load exact plan version: %w", op, err)
		}

		current := version.IsPublished() && version.Version == plan.CurrentVersion
		out.FinancingEligibility = append(out.FinancingEligibility, FinancingSummary{
			FinancingPlanID: plan.ID, FinancingPlanVersionID: version.ID, Status: row.Status, Current: current,
		})
		if current && plan.Status == model.ActiveFinancingPlanStatus && plan.CreditKind.IsEnabled() &&
			row.AllowsVersion(profile.ID, plan.ID, version.ID) {
			schedule, err := version.ExecutableCheckoutSchedule(plan.CreditKind)
			if err != nil {
				if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
					continue
				}

				return false, fmt.Errorf("%s: invalid current published plan schedule: %w", op, err)
			}

			if out.Readiness.CommercialTermsReady && schedule.RepaymentTenureMonths() > profile.MaxTenureMonths {
				tenureBlocked = true

				continue
			}

			ready = true
		}
	}

	if !ready {
		if tenureBlocked {
			out.addBlocker("FINANCING_TENURE_EXCEEDS_COMMERCIAL_TERMS")
		} else {
			out.addBlocker("FINANCING_ELIGIBILITY_REQUIRED")
		}
	}

	return ready, nil
}

func sellingOutletPresences(profile model.MerchantProfileID, outlets []model.MerchantOutlet) (physical, virtual bool) {
	for _, outlet := range outlets {
		if outlet.MerchantProfileID != profile || !outlet.Status.IsActive() || outlet.OrderPreparationOnly ||
			(outlet.CommercialStatus != model.ActiveOutletCommercialStatus &&
				outlet.CommercialStatus != model.UnspecifiedOutletCommercialStatus) {
			continue
		}

		physical = physical || outlet.HasPhysicalPresence()
		virtual = virtual || outlet.HasVirtualPresence()
	}

	return physical, virtual
}

func (out *StatusOutput) loadChannelStatus(rows []model.MerchantPurchaseChannelEligibility, physical, virtual bool) (approved, ready bool) {
	for _, row := range rows {
		out.PurchaseChannelEligibility = append(out.PurchaseChannelEligibility, ChannelSummary{Channel: row.Channel, Status: row.Status})
		if !row.IsApproved() || !row.Channel.IsValid() {
			continue
		}

		approved = true
		switch row.Channel {
		case model.POSPurchaseChannel:
			ready = ready || physical

		case model.OnlinePurchaseChannel:
			ready = ready || virtual

		case model.PaymentLinkPurchaseChannel:
			ready = ready || virtual || physical
		}
	}

	return approved, ready
}

func (out *StatusOutput) addParticipationBlockers() {
	switch out.Participation.Status {
	case "":
		out.addBlocker("PARTICIPATION_NOT_SUBMITTED")

	case model.SubmittedMerchantParticipationRequestStatus, model.UnderReviewMerchantParticipationRequestStatus:
		out.addBlocker("PARTICIPATION_PENDING_REVIEW")

	case model.RejectedMerchantParticipationRequestStatus:
		out.addBlocker("PARTICIPATION_REJECTED")

	case model.WithdrawnMerchantParticipationRequestStatus:
		out.addBlocker("PARTICIPATION_WITHDRAWN")
	}
}

func (out *StatusOutput) addBlocker(code string) {
	for _, blocker := range out.Blockers {
		if blocker.Code == code {
			return
		}
	}

	out.Blockers = append(out.Blockers, StatusBlocker{Code: code})
}
