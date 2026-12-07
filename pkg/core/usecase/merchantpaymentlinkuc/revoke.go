package merchantpaymentlinkuc

import (
	"context"
	"fmt"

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
					now := uc.clock.Now().UTC()

					seed, err := linkQ.LockByID(ctx, input.LinkID)
					if err != nil {
						return mapLinkNotFound(fmt.Errorf("%s: lock link: %w", op, err))
					}

					if seed.ExternalMerchantID != input.ExternalMerchantID {
						return linkOwnershipError(
							fmt.Errorf("%s: link does not belong to merchant", op),
						)
					}

					versions, err := linkQ.LockVersionsForRotation(ctx, seed.RootLinkID)
					if err != nil {
						return fmt.Errorf("%s: lock versions: %w", op, err)
					}

					revokedIDs := make([]model.MerchantPaymentLinkID, 0, len(versions))

					for _, version := range versions {
						switch version.Status {
						case model.ActiveMerchantPaymentLinkStatus, model.RetiringMerchantPaymentLinkStatus:
							revoked, err := linkQ.MarkRevoked(ctx, version.ID, now)
							if err != nil {
								return fmt.Errorf("%s: revoke version: %w", op, err)
							}

							revokedIDs = append(revokedIDs, revoked.ID)

						default:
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
