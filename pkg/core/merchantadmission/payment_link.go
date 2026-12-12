package merchantadmission

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PaymentLinkGuard admits new purchases from the exact historical source version.
type PaymentLinkGuard struct {
	links     repo.MerchantPaymentLink
	outlets   repo.MerchantOutlet
	versions  repo.MerchantReferenceVersions
	reference extmerchant.ReferenceClient
	clock     clock.Clock
}

// NewPaymentLinkGuard requires the source repository and authoritative Merchant and Outlet references.
func NewPaymentLinkGuard(
	links repo.MerchantPaymentLink,
	outlets repo.MerchantOutlet,
	versions repo.MerchantReferenceVersions,
	reference extmerchant.ReferenceClient,
	clk clock.Clock,
) (*PaymentLinkGuard, error) {
	const op = "merchantadmission.NewPaymentLinkGuard"

	g := &PaymentLinkGuard{links: links, outlets: outlets, versions: versions, reference: reference, clock: clk}
	if err := g.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return g, nil
}

// Validate checks dependencies before checkout or contract construction.
func (g *PaymentLinkGuard) Validate() error {
	const op = "merchantadmission.PaymentLinkGuard.Validate"

	if g == nil || g.links == nil || g.outlets == nil || g.versions == nil || g.reference == nil || g.clock == nil {
		return fmt.Errorf("%s: link, outlet, version repository, reference, and clock are required", op)
	}

	return nil
}

// Source reads the immutable attribution of the exact source version.
func (g *PaymentLinkGuard) Source(
	ctx context.Context,
	conn repo.Conn,
	linkID model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	q := g.links.Conn(conn)
	return q.GetByID(ctx, linkID)
}

// Preflight fetches current commercial evidence for the link's identified outlet.
func (g *PaymentLinkGuard) Preflight(
	ctx context.Context,
	link model.MerchantPaymentLink,
) (extmerchant.AdmissionEvidence, error) {
	return PreflightCommercial(
		ctx,
		g.reference,
		link.ExternalMerchantID,
		link.ExternalOutletID,
		model.PaymentLinkPurchaseChannel,
	)
}

// CheckPaymentLinkOutlet checks the local merchant/outlet binding and sales surface.
// It is not a substitute for a fresh external commercial reference on a write.
func CheckPaymentLinkOutlet(merchant model.MerchantProfile, outlet model.MerchantOutlet) error {
	if err := CheckLocalOutlet(merchant, outlet); err != nil {
		return err
	}

	if outlet.ID.IsZero() || outlet.ExternalOutletID.IsZero() ||
		(!outlet.HasPhysicalPresence() && !outlet.HasVirtualPresence()) {
		return denied("source outlet does not support a sales surface")
	}

	return nil
}

// RequireCurrent fences a new Checkout against merchant/outlet versions and source
// lifecycle. The caller has locked merchant and outlet rows before this call.
func (g *PaymentLinkGuard) RequireCurrent(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
	evidence extmerchant.AdmissionEvidence,
) error {
	versionQ := g.versions.Tx(tx)
	if err := RequirePaymentLinkReference(ctx, versionQ, merchant, outlet, evidence); err != nil {
		return err
	}

	return g.requireSource(ctx, tx, linkID, merchant, outlet)
}

// RequirePaymentLinkReference locks the exact Merchant and Outlet observations
// in the established order before link/source locks or writes.
func RequirePaymentLinkReference(
	ctx context.Context,
	versions repo.MerchantReferenceVersionTxQueryer,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
	evidence extmerchant.AdmissionEvidence,
) error {
	const op = "merchantadmission.RequirePaymentLinkReference"

	if err := CheckPaymentLinkOutlet(merchant, outlet); err != nil {
		return err
	}

	if !evidence.Covers(merchant.ExternalMerchantID, outlet.ExternalOutletID) ||
		evidence.Versions.MerchantAggregateVersion <= 0 ||
		merchant.AggregateVersion > evidence.Versions.MerchantAggregateVersion ||
		outlet.AggregateVersion > evidence.Versions.OutletAggregateVersion {
		return denied("source outlet authority is missing or stale")
	}

	if err := evidence.RequireCurrent(ctx, versions); err != nil {
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: verify merchant and outlet versions: %w", op, err))
	}

	return nil
}

// CheckUsable applies local source checks without a fresh commercial call.
func (g *PaymentLinkGuard) CheckUsable(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
) error {
	return g.requireSource(ctx, tx, linkID, merchant, outlet)
}

// requireSource serializes exact-source use against all mutations of its root.
func (g *PaymentLinkGuard) requireSource(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
) error {
	if err := CheckPaymentLinkOutlet(merchant, outlet); err != nil {
		return err
	}

	links := g.links.Tx(tx)
	source, err := links.GetByID(ctx, linkID)
	if err != nil {
		return checkError("read source payment link", err)
	}

	if source.RootLinkID.IsZero() || source.MerchantProfileID != merchant.ID ||
		source.MerchantOutletID != outlet.ID || source.ExternalMerchantID != merchant.ExternalMerchantID ||
		source.ExternalOutletID != outlet.ExternalOutletID {
		return denied("source payment link is outside the merchant outlet")
	}

	if _, err := links.LockByID(ctx, source.RootLinkID); err != nil {
		return checkError("lock root payment link", err)
	}

	current, err := links.GetByID(ctx, linkID)
	if err != nil {
		return checkError("reload exact source payment link", err)
	}

	if current.RootLinkID != source.RootLinkID ||
		current.MerchantOutletID != source.MerchantOutletID ||
		current.PurchaseChannel != model.PaymentLinkPurchaseChannel ||
		!current.IsAcceptableAt(g.clock.Now().UTC()) {
		return denied("source payment link no longer admits a new purchase")
	}

	return nil
}

// CheckUsableForAllocation reuses the merchant, outlet and reference fences
// already acquired for the exact frozen allocation by Merchant Admission.
func (g *PaymentLinkGuard) CheckUsableForAllocation(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outletID model.MerchantOutletID,
) error {
	outlets := g.outlets.Tx(tx)
	outlet, err := outlets.GetByID(ctx, outletID)
	if err != nil {
		return checkError("read allocated outlet", err)
	}

	return g.CheckUsable(ctx, tx, linkID, merchant, outlet)
}

// CheckSnapshot is a provisional read for display only. Writes use RequireCurrent.
func (g *PaymentLinkGuard) CheckSnapshot(
	ctx context.Context,
	conn repo.Conn,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
) error {
	links := g.links.Conn(conn)
	source, err := links.GetByID(ctx, linkID)
	if err != nil {
		return checkError("read source version", err)
	}

	if source.MerchantProfileID != merchant.ID || source.MerchantOutletID != outlet.ID ||
		source.ExternalMerchantID != merchant.ExternalMerchantID || source.ExternalOutletID != outlet.ExternalOutletID ||
		source.PurchaseChannel != model.PaymentLinkPurchaseChannel || !source.IsAcceptableAt(g.clock.Now().UTC()) {
		return denied("source link is no longer usable")
	}

	if err := CheckPaymentLinkOutlet(merchant, outlet); err != nil {
		return err
	}

	current, err := links.OutletProjectionCurrent(ctx, merchant, outlet)
	if err != nil {
		return checkError("check local reference versions", err)
	}

	if !current {
		return denied("source outlet projection is behind local reference knowledge")
	}

	return nil
}
