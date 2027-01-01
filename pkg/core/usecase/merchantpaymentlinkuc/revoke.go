package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Revoke administratively invalidates the active and retiring versions of a
// logical payment link.
func (uc *UseCase) Revoke(ctx context.Context, input RevokeInput) (RevokeOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.Revoke"

	if input.ExternalMerchantID.IsZero() {
		return RevokeOutput{}, merchantIDRequiredError()
	}

	if input.LinkID.IsZero() {
		return RevokeOutput{}, linkIDRequiredError()
	}

	var output RevokeOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					linkQ := uc.paymentLink.Tx(tx)
					managed, err := linkQ.GetManagedByID(ctx, input.LinkID)
					if err != nil {
						return mapLinkNotFound(fmt.Errorf("%s: load link attribution: %w", op, err))
					}

					err = authorizeManagedLink(input.ExternalMerchantID, input.OutletScope, managed)
					if err != nil {
						return err
					}

					if managed.IsPublishedPoint() {
						revoked, revokeErr := uc.revokePublishedPointLink(ctx, tx, managed)
						if revokeErr != nil {
							return revokeErr
						}

						output = revoked
						return nil
					}

					seed, err := linkQ.GetByID(ctx, input.LinkID)
					if err != nil {
						return mapLinkNotFound(fmt.Errorf("%s: load link attribution: %w", op, err))
					}

					err = authorizeOutlet(input.ExternalMerchantID, input.OutletScope, seed)
					if err != nil {
						return err
					}

					seed, err = lockLinkRoot(ctx, linkQ, seed)
					if err != nil {
						return err
					}

					versions, err := linkQ.LockVersionsForRotation(ctx, seed.RootLinkID)
					if err != nil {
						return fmt.Errorf("%s: lock versions: %w", op, err)
					}

					now := uc.clock.Now().UTC()
					revokedIDs := make([]model.MerchantPaymentLinkID, 0, len(versions))

					for _, version := range versions {
						err = authorizeChainVersion(seed, version)
						if err != nil {
							return err
						}

						revoked, err := linkQ.MarkRevoked(ctx, version.ID, now)
						if err != nil {
							return fmt.Errorf("%s: revoke version: %w", op, err)
						}

						revokedIDs = append(revokedIDs, revoked.ID)
						now = revoked.UpdatedAt
					}

					// Once no live version remains, durable status and timestamp
					// reproduce the first revocation without new effects.
					if len(revokedIDs) == 0 {
						history, err := linkQ.ListHistoryByRoot(ctx, seed.RootLinkID)
						if err != nil {
							return fmt.Errorf("%s: load revocation history: %w", op, err)
						}

						for i := len(history) - 1; i >= 0; i-- {
							version := history[i]
							err = authorizeChainVersion(seed, version)
							if err != nil {
								return err
							}

							if version.Status == model.RevokedMerchantPaymentLinkStatus {
								revokedIDs = append(revokedIDs, version.ID)
								now = version.UpdatedAt
							}
						}

						if len(revokedIDs) == 0 {
							return noActiveLinkError(fmt.Errorf("%s: no live version or prior revocation", op))
						}
					}

					output = RevokeOutput{
						RootLinkID: seed.RootLinkID,
						RevokedIDs: revokedIDs,
						RevokedAt:  now,
					}

					return nil
				},
			)
		},
	)
	if err != nil {
		return RevokeOutput{}, err
	}

	return output, nil
}

// RevokeInput identifies a link version (or any version in its root) to revoke.
type RevokeInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
}

// RevokeOutput reports the revoked active/retiring versions of the root.
type RevokeOutput struct {
	RootLinkID model.MerchantPaymentLinkID
	RevokedIDs []model.MerchantPaymentLinkID
	RevokedAt  time.Time
}
