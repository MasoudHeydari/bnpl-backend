package merchantadmission

import (
	"context"
	"errors"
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
	presences repo.MerchantPresence
	reference extmerchant.PresenceClient
	clock     clock.Clock
}

// NewPaymentLinkGuard requires the source repository and authoritative Presence reference.
func NewPaymentLinkGuard(
	links repo.MerchantPaymentLink,
	outlets repo.MerchantOutlet,
	presences repo.MerchantPresence,
	reference extmerchant.PresenceClient,
	clk clock.Clock,
) (*PaymentLinkGuard, error) {
	const op = "merchantadmission.NewPaymentLinkGuard"

	g := &PaymentLinkGuard{links: links, outlets: outlets, presences: presences, reference: reference, clock: clk}
	if err := g.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return g, nil
}

// Validate checks dependencies before checkout or contract construction.
func (g *PaymentLinkGuard) Validate() error {
	const op = "merchantadmission.PaymentLinkGuard.Validate"

	if g == nil || g.links == nil || g.outlets == nil || g.presences == nil || g.reference == nil || g.clock == nil {
		return fmt.Errorf("%s: link, outlet, presence, reference, and clock are required", op)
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

// Preflight obtains current authoritative Presence evidence outside all transactions.
func (g *PaymentLinkGuard) Preflight(
	ctx context.Context,
	link model.MerchantPaymentLink,
) (extmerchant.PresenceRef, error) {
	const op = "merchantadmission.PaymentLinkGuard.Preflight"

	evidence, err := extmerchant.AdmitPaymentLinkCreate(
		ctx,
		g.reference,
		link.ExternalMerchantID,
		link.ExternalOutletID,
		link.ExternalPresenceID,
	)
	if err != nil {
		if errors.Is(err, extmerchant.ErrPaymentLinkCreateNotAllowed) || errors.Is(err, extmerchant.ErrReferenceNotFound) {
			return extmerchant.PresenceRef{}, denied("source presence no longer admits new purchases")
		}

		return extmerchant.PresenceRef{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: %w", op, err))
	}

	return evidence, nil
}

// CheckLocalPresence rejects inactive or inconsistent local attribution.
func CheckLocalPresence(
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
	presence model.MerchantPresence,
	expected model.ExternalMerchantPresenceID,
) error {
	if err := CheckLocalOutlet(merchant, outlet); err != nil {
		return err
	}

	if presence.ID.IsZero() || expected.IsZero() ||
		presence.ExternalPresenceID != expected ||
		presence.MerchantProfileID != merchant.ID || presence.MerchantOutletID != outlet.ID ||
		presence.ExternalMerchantID != merchant.ExternalMerchantID || presence.ExternalOutletID != outlet.ExternalOutletID ||
		!presence.Kind.IsValid() || presence.AggregateVersion <= 0 || !presence.Status.IsActive() {
		return denied("source presence is not active or is inconsistent with the merchant outlet")
	}

	return nil
}

// CheckEffectivePresence validates what the version-aware upsert actually returned.
func CheckEffectivePresence(
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
	presence model.MerchantPresence,
	evidence extmerchant.PresenceRef,
) error {
	const op = "merchantadmission.CheckEffectivePresence"

	if presence.AggregateVersion < evidence.AggregateVersion ||
		(presence.AggregateVersion == evidence.AggregateVersion &&
			(presence.Kind != evidence.Kind || presence.Status != model.MerchantPresenceStatus(evidence.Status))) {
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: inconsistent presence projection version", op))
	}

	return CheckLocalPresence(merchant, outlet, presence, evidence.PresenceID)
}

// RequireCurrent fences an initial write against current source lifecycle and
// Presence. Caller has locked merchant then outlet. Presence precedes root so
// rotation may take FK parent locks in the same order.
func (g *PaymentLinkGuard) RequireCurrent(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
	evidence extmerchant.PresenceRef,
) error {
	const op = "merchantadmission.PaymentLinkGuard.RequireCurrent"

	return g.requireSource(ctx, tx, linkID, merchant, outlet, func(
		q repo.MerchantPresenceTxQueryer,
		source model.MerchantPaymentLink,
	) (model.MerchantPresence, error) {
		if !evidence.BelongsTo(merchant.ExternalMerchantID, outlet.ExternalOutletID) ||
			evidence.PresenceID != source.ExternalPresenceID ||
			!evidence.ValidVersions() || !evidence.Kind.IsValid() ||
			evidence.Status != extmerchant.OperationalStatusActive {
			return model.MerchantPresence{}, denied("missing current authority for source presence")
		}

		presence, err := q.UpsertProjection(
			ctx,
			model.MerchantPresence{
				MerchantProfileID:  merchant.ID,
				MerchantOutletID:   outlet.ID,
				ExternalMerchantID: evidence.MerchantID,
				ExternalOutletID:   evidence.OutletID,
				ExternalPresenceID: evidence.PresenceID,
				Kind:               evidence.Kind,
				Status:             model.MerchantPresenceStatus(evidence.Status),
				DisplayName:        evidence.DisplayName,
				AggregateVersion:   evidence.AggregateVersion,
			},
			g.clock.Now().UTC(),
		)
		if err != nil {
			return model.MerchantPresence{}, fmt.Errorf("%s: refresh presence: %w", op, err)
		}

		return presence, CheckEffectivePresence(merchant, outlet, presence, evidence)
	})
}

// CheckUsable checks local admission for a non-financial transition. New
// commitments separately refresh authoritative Presence evidence.
func (g *PaymentLinkGuard) CheckUsable(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
) error {
	return g.requireSource(ctx, tx, linkID, merchant, outlet, func(
		q repo.MerchantPresenceTxQueryer,
		source model.MerchantPaymentLink,
	) (model.MerchantPresence, error) {
		presence, err := q.LockByExternalPresenceID(ctx, source.ExternalPresenceID)
		if err != nil {
			return model.MerchantPresence{}, checkError("lock source presence", err)
		}

		return presence, CheckLocalPresence(merchant, outlet, presence, source.ExternalPresenceID)
	})
}

// requireSource serializes exact-source use against all mutations of its root.
func (g *PaymentLinkGuard) requireSource(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
	loadPresence func(repo.MerchantPresenceTxQueryer, model.MerchantPaymentLink) (model.MerchantPresence, error),
) error {
	if err := CheckLocalOutlet(merchant, outlet); err != nil {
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

	presences := g.presences.Tx(tx)
	presence, err := loadPresence(presences, source)
	if err != nil {
		return err
	}

	if presence.ID != source.MerchantPresenceID {
		return denied("source payment link is not bound to the effective presence")
	}

	if _, err := links.LockByID(ctx, source.RootLinkID); err != nil {
		return checkError("lock root payment link", err)
	}

	current, err := links.GetByID(ctx, linkID)
	if err != nil {
		return checkError("reload exact source payment link", err)
	}

	if current.RootLinkID != source.RootLinkID ||
		current.MerchantPresenceID != source.MerchantPresenceID ||
		current.PurchaseChannel != model.PaymentLinkPurchaseChannel ||
		!current.IsAcceptableAt(g.clock.Now().UTC()) {
		return denied("source payment link no longer admits a new purchase")
	}

	return nil
}

// RequireCurrentForAllocation reuses the outlet lock already acquired by
// Merchant Admission for the exact frozen allocation.
func (g *PaymentLinkGuard) RequireCurrentForAllocation(
	ctx context.Context,
	tx repo.Tx,
	linkID model.MerchantPaymentLinkID,
	merchant model.MerchantProfile,
	outletID model.MerchantOutletID,
	evidence extmerchant.PresenceRef,
) error {
	outlets := g.outlets.Tx(tx)
	outlet, err := outlets.GetByID(ctx, outletID)
	if err != nil {
		return checkError("read allocated outlet", err)
	}

	return g.RequireCurrent(
		ctx,
		tx,
		linkID,
		merchant,
		outlet,
		evidence,
	)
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

	presences := g.presences.Conn(conn)
	presence, err := presences.GetByID(ctx, source.MerchantPresenceID)
	if err != nil {
		return checkError("read source presence", err)
	}

	return CheckLocalPresence(merchant, outlet, presence, source.ExternalPresenceID)
}
