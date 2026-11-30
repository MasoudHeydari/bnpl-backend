package merchantreferenceuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessMerchantLifecycle refreshes the merchant projection and all outlets.
func (uc *UseCase) ProcessMerchantLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = true
	input.SingleOutletOnly = false
	return uc.process(ctx, input)
}

// ProcessOutletLifecycle refreshes one outlet projection.
func (uc *UseCase) ProcessOutletLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = false
	input.SingleOutletOnly = true
	return uc.process(ctx, input)
}

// ProcessParticipationLifecycle refreshes merchant + outlet projections after
// participation snapshot changes. Does not create BNPL accounts.
func (uc *UseCase) ProcessParticipationLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = true
	input.SingleOutletOnly = false
	return uc.process(ctx, input)
}

func (uc *UseCase) process(ctx context.Context, input LifecycleInput) error {
	const op = "merchantreferenceuc.process"

	if input.MerchantID.IsZero() ||
		input.Event.EventID == "" ||
		input.Event.PayloadFingerprint == "" ||
		input.AggregateVersion <= 0 {
		return fmt.Errorf("%s: invalid lifecycle identity", op)
	}

	if input.SingleOutletOnly && input.OutletID.IsZero() {
		return fmt.Errorf("%s: outlet id required", op)
	}

	var alreadyProcessed bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		inboxQ := uc.inbox.Conn(conn)
		row, err := inboxQ.GetBySourceAndEventID(ctx, input.Event.SourceService, input.Event.EventID)
		if err == nil {
			if row.PayloadFingerprint != input.Event.PayloadFingerprint {
				return fmt.Errorf("%s: inbox fingerprint conflict", op)
			}

			alreadyProcessed = row.Status == model.ProcessedInboxStatus
			return nil
		}

		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return err
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("%s: read inbox: %w", op, err)
	}

	if alreadyProcessed {
		return nil
	}

	merchantRef, err := uc.reference.GetMerchant(ctx, input.MerchantID)
	if err != nil {
		if errors.Is(err, merchant.ErrReferenceNotFound) || errors.Is(err, merchant.ErrBlocked) {
			return err
		}

		return fmt.Errorf("%s: get merchant reference: %w", op, err)
	}

	if merchantRef.MerchantID != input.MerchantID {
		return fmt.Errorf("%s: merchant id mismatch: %w", op, merchant.ErrBlocked)
	}

	var outletRefs []merchant.OutletRef
	if input.SingleOutletOnly {
		outletRef, err := uc.reference.GetOutlet(ctx, input.MerchantID, input.OutletID)
		if err != nil {
			if errors.Is(err, merchant.ErrReferenceNotFound) || errors.Is(err, merchant.ErrBlocked) {
				return err
			}

			return fmt.Errorf("%s: get outlet reference: %w", op, err)
		}

		outletRefs = []merchant.OutletRef{outletRef}
	} else if input.InvalidateOutlets {
		outletRefs, err = uc.listAllOutlets(ctx, input.MerchantID)
		if err != nil {
			return fmt.Errorf("%s: list outlets: %w", op, err)
		}
	}

	now := uc.clock.Now()
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			inboxQ := uc.inbox.Tx(tx)
			profileQ := uc.profiles.Tx(tx)
			outletQ := uc.outlets.Tx(tx)

			inbox, acquired, err := inboxQ.AcquireForProcessing(ctx, input.Event, now)
			if err != nil {
				return err
			}

			switch acquired {
			case model.InboxAcquireAlreadyProcessed:
				return nil

			case model.InboxAcquireNew:
				// continue

			default:
				return fmt.Errorf("%s: inbox acquire conflict", op)
			}

			commercialStatus, err := mapMerchantCommercialStatus(merchantRef.CommercialStatus)
			if err != nil {
				return err
			}

			// Lifecycle never creates BNPL accounts — only refreshes existing projections.
			// Merchant commercial status is stored separately and never rewrites
			// the BNPL-owned MerchantProfile.Status.
			_, err = profileQ.ApplyReferenceProjection(
				ctx,
				input.MerchantID,
				merchantRef.TradeName,
				commercialStatus,
				merchantRef.AggregateVersion,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: apply merchant projection: %w", op, err)
			}

			profile, err := profileQ.GetByMerchantID(ctx, input.MerchantID)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					// No local BNPL account yet — still mark inbox processed.
					_, err = inboxQ.MarkProcessed(ctx, inbox.ID, now, now)
					return err
				}

				return err
			}

			for _, outletRef := range outletRefs {
				if outletRef.MerchantID != input.MerchantID {
					return fmt.Errorf("%s: outlet merchant mismatch: %w", op, merchant.ErrBlocked)
				}

				outletStatus, err := mapOutletStatus(outletRef.Status)
				if err != nil {
					return err
				}

				jurisdiction := profile.Jurisdiction
				if !jurisdiction.IsValid() {
					jurisdiction = model.IRJurisdiction
				}

				_, err = outletQ.UpsertReferenceProjection(
					ctx,
					profile.ID,
					input.MerchantID,
					outletRef.OutletID,
					outletRef.DisplayName,
					outletStatus,
					outletRef.Presences,
					jurisdiction,
					outletRef.AggregateVersion,
					now,
				)
				if err != nil {
					return fmt.Errorf("%s: apply outlet projection: %w", op, err)
				}
			}

			_, err = inboxQ.MarkProcessed(ctx, inbox.ID, now, now)
			return err
		})
	})
	if err != nil {
		return fmt.Errorf("%s: persist projections: %w", op, err)
	}

	return nil
}

func (uc *UseCase) listAllOutlets(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) ([]merchant.OutletRef, error) {
	const op = "merchantreferenceuc.listAllOutlets"

	const pageSize = 100
	var (
		token   string
		outlets []merchant.OutletRef
	)
	for {
		page, err := uc.reference.ListMerchantOutlets(ctx, merchantID, pageSize, token)
		if err != nil {
			if errors.Is(err, merchant.ErrReferenceNotFound) || errors.Is(err, merchant.ErrBlocked) {
				return nil, err
			}

			return nil, fmt.Errorf("%s: %w", op, err)
		}

		outlets = append(outlets, page.Outlets...)
		if page.NextPageToken == "" {
			return outlets, nil
		}

		token = page.NextPageToken
	}
}
