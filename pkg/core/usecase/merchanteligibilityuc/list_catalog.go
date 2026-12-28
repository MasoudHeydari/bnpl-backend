package merchanteligibilityuc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListCatalog reports discovery, application, merchant approval and local
// purchase readiness separately in one PostgreSQL snapshot. It never grants
// a checkout or bypasses the customer's Policy Maker and channel admission.
func (uc *UseCase) ListCatalog(ctx context.Context, input ListCatalogInput) ([]CatalogEntry, error) {
	const op = "merchanteligibilityuc.UseCase.ListCatalog"
	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantFinancingEligibilitiesReadMerchant, false)
	if err != nil {
		return nil, err
	}

	entries := []CatalogEntry{}
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.financingPlan.Tx(tx)
			plans, err := planQ.List(ctx, repo.FinancingPlanListFilter{Status: model.ActiveFinancingPlanStatus, CatalogVisibleOnly: true, Limit: maxCatalogPlans})
			if err != nil {
				return fmt.Errorf("%s: list financing plans: %w", op, err)
			}

			type versionKey struct {
				plan    model.FinancingPlanID
				version model.FinancingPlanVersionID
			}
			byVersion := make(map[versionKey]model.MerchantFinancingEligibility)
			var profile model.MerchantProfile
			hasProfile := false
			if workspace.Scope.IsAllOutlets() {
				merchantProfileQ := uc.merchantProfile.Tx(tx)
				profile, err = merchantProfileQ.GetByMerchantID(ctx, workspace.MerchantID)
				if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return fmt.Errorf("%s: load merchant profile: %w", op, err)
				}

				hasProfile = err == nil
			}

			localReady := false
			if hasProfile {
				financingEligibleQ := uc.financingEligible.Tx(tx)
				rows, err := financingEligibleQ.ListByMerchantProfileID(ctx, profile.ID, "")
				if err != nil {
					return fmt.Errorf("%s: list exact merchant eligibilities: %w", op, err)
				}

				for _, row := range rows {
					byVersion[versionKey{row.FinancingPlanID, row.FinancingPlanVersionID}] = row
				}

				if profile.Status.IsActive() && (profile.CommercialStatus == model.UnspecifiedMerchantCommercialStatus ||
					profile.CommercialStatus == model.ActiveMerchantCommercialStatus) {
					localReady, err = uc.catalogLocalReady(ctx, tx, profile)
					if err != nil {
						return err
					}
				}
			}

			for _, plan := range plans {
				if !plan.CatalogVisible {
					continue
				}

				version, err := planQ.GetVersionByNumber(ctx, plan.ID, plan.CurrentVersion)
				if err != nil {
					return fmt.Errorf("%s: load current plan version: %w", op, err)
				}

				rule := model.CatalogRuleForFinancingPlan(plan, version)
				if !rule.Visible {
					continue
				}

				scheduleErr := version.ValidateExecutableCheckoutSchedule(plan.CreditKind)
				if scheduleErr != nil && !errors.Is(scheduleErr, model.ErrFinancingPlanScheduleUnsupported) {
					return fmt.Errorf("%s: malformed published financing plan schedule: %w", op, scheduleErr)
				}

				executable := scheduleErr == nil
				selectable := rule.Requestable && executable
				rule.Requestable = selectable && hasProfile && !profile.Status.IsTerminal()
				entry := CatalogEntry{
					Plan:                              plan,
					VersionID:                         version.ID,
					InstallmentCount:                  version.InstallmentCount,
					Rule:                              rule,
					SelectableForInitialParticipation: selectable,
				}
				if row, ok := byVersion[versionKey{plan.ID, version.ID}]; ok {
					entry.Eligibility = &row
					entry.Approved = row.AllowsVersion(profile.ID, plan.ID, version.ID)
				}

				entry.Enabled = entry.Approved && localReady && executable && plan.CreditKind.IsEnabled()
				entries = append(entries, entry)
			}

			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return entries, nil
}

func (uc *UseCase) catalogLocalReady(ctx context.Context, tx repo.Tx, profile model.MerchantProfile) (bool, error) {
	const op = "merchanteligibilityuc.UseCase.catalogLocalReady"

	at := uc.clock.Now().UTC()
	agreementsQ := uc.agreements.Tx(tx)
	agreement, err := agreementsQ.FindEffectiveForMerchant(ctx, profile.ID, model.MerchantCooperationAgreementType, at)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("%s: catalog cooperation agreement: %w", op, err)
	}

	if !agreement.IsEffectiveAt(at) || agreement.GoverningSince == nil ||
		strings.TrimSpace(agreement.DocumentStorageKey) == "" {
		return false, nil
	}

	versionsQ := uc.versions.Tx(tx)
	floor, err := versionsQ.OfficialMerchantFloor(ctx, profile.ExternalMerchantID)
	if err != nil {
		return false, fmt.Errorf("%s: load official merchant reference floor: %w", op, err)
	}

	attributed := model.CheckLocalMerchantAgreementAttribution(agreement.PartySnapshot, profile, floor) == nil
	if !attributed {
		return false, nil
	}

	acceptances, err := agreementsQ.ListAcceptances(ctx, agreement.ID)
	if err != nil {
		return false, fmt.Errorf("%s: catalog cooperation agreement acceptances: %w", op, err)
	}

	if !agreement.HasRequiredAcceptances(acceptances) {
		return false, nil
	}

	channelEligibleQ := uc.channelEligible.Tx(tx)
	channels, err := channelEligibleQ.ListByMerchantProfileID(ctx, profile.ID, model.ApprovedEligibilityStatus)
	if err != nil {
		return false, fmt.Errorf("%s: catalog purchase channels: %w", op, err)
	}

	for _, channel := range channels {
		if channel.IsApproved() && channel.Channel.IsValid() {
			return true, nil
		}
	}

	return false, nil
}

// ListCatalogInput lists the financing catalog for the authenticated merchant.
type ListCatalogInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext
}
