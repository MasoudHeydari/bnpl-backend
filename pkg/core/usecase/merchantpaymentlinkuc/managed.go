package merchantpaymentlinkuc

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func toManagedLinkView(link model.ManagedMerchantPaymentLink, now time.Time) LinkView {
	view := LinkView{
		LinkID:             link.ID,
		RootLinkID:         link.RootLinkID,
		ExternalMerchantID: link.ExternalMerchantID,
		PurchaseChannel:    link.PurchaseChannel,
		Version:            link.Version,
		Status:             link.Status,
		LifecycleUsable:    link.IsAcceptableAt(now),
		ValidFrom:          link.ValidFrom,
		ValidUntil:         link.ValidUntil,
		CreatedAt:          link.CreatedAt,
		UpdatedAt:          link.UpdatedAt,
		PreviewOnly:        link.IsPoint() && !link.IsPublishedPoint(),
	}
	if link.ExternalOutletID != nil {
		view.ExternalOutletID = *link.ExternalOutletID
	}

	if link.MerchantAcceptancePointID != nil {
		pointID := *link.MerchantAcceptancePointID
		view.PointID = &pointID
	}

	if link.PointActivationRevision != nil {
		view.ActivationRevision = *link.PointActivationRevision
		view.PointPlan = link.PointPlan
	}

	return view
}

func authorizeManagedLink(
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	link model.ManagedMerchantPaymentLink,
) error {
	const op = "merchantpaymentlinkuc.authorizeManagedLink"

	if link.ExternalMerchantID != merchantID {
		return linkOwnershipError(fmt.Errorf("%s: link is outside the current merchant workspace", op))
	}

	if link.IsPublishedPoint() {
		if !scope.IsAllOutlets() {
			return linkOwnershipError(fmt.Errorf("%s: point payment links require merchant-wide scope", op))
		}

		return nil
	}

	if link.IsPoint() {
		return linkNotFoundError(fmt.Errorf("%s: unpublished point link is not merchant-managed", op))
	}

	if link.ExternalOutletID == nil || !scope.AllowsOutlet(*link.ExternalOutletID) {
		return linkOwnershipError(fmt.Errorf("%s: link is outside the current merchant workspace", op))
	}

	return nil
}

func authorizeManagedChain(seed, link model.ManagedMerchantPaymentLink) error {
	const op = "merchantpaymentlinkuc.authorizeManagedChain"

	if link.RootLinkID != seed.RootLinkID ||
		link.ExternalMerchantID != seed.ExternalMerchantID ||
		link.MerchantProfileID != seed.MerchantProfileID {
		return fmt.Errorf("%s: inconsistent merchant payment link chain", op)
	}

	if seed.IsPublishedPoint() != link.IsPublishedPoint() {
		return fmt.Errorf("%s: mixed point and outlet chain", op)
	}

	if seed.IsPublishedPoint() {
		if seed.MerchantAcceptancePointID == nil || link.MerchantAcceptancePointID == nil ||
			*seed.MerchantAcceptancePointID != *link.MerchantAcceptancePointID ||
			seed.PointActivationRevision == nil || link.PointActivationRevision == nil ||
			*seed.PointActivationRevision != *link.PointActivationRevision {
			return fmt.Errorf("%s: published point chain changed identity", op)
		}

		return nil
	}

	if seed.ExternalOutletID == nil || link.ExternalOutletID == nil ||
		*seed.ExternalOutletID != *link.ExternalOutletID ||
		seed.MerchantOutletID == nil || link.MerchantOutletID == nil ||
		*seed.MerchantOutletID != *link.MerchantOutletID {
		return fmt.Errorf("%s: inconsistent merchant payment link chain", op)
	}

	return nil
}

func pointScopeFromManaged(link model.ManagedMerchantPaymentLink) (model.MerchantPointPaymentLinkScope, error) {
	if !link.IsPublishedPoint() || link.MerchantAcceptancePointID == nil {
		return model.MerchantPointPaymentLinkScope{}, fmt.Errorf("published point link scope is missing")
	}

	return model.MerchantPointPaymentLinkScope{
		MerchantProfileID:  link.MerchantProfileID,
		ExternalMerchantID: link.ExternalMerchantID,
		AcceptancePointID:  *link.MerchantAcceptancePointID,
	}, nil
}
