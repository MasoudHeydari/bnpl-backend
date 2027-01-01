package merchantsettlementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// QuoteActivation loads the terms fixed at Contract creation. Current
// assignments and issue-time Agreement policies never substitute for the pin.
func (uc *UseCase) QuoteActivation(ctx context.Context, contract model.Contract) (ActivationQuote, error) {
	const op = "merchantsettlementuc.UseCase.QuoteActivation"

	if err := validateQuoteContract(contract); err != nil {
		return ActivationQuote{}, err
	}

	var quote ActivationQuote
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			commissionQ := uc.commission.Tx(tx)
			pinned, err := commissionQ.GetQuoteByContractID(ctx, contract.ID)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: load frozen merchant terms: %w", op, err))
			}

			quote, err = uc.replayPinnedQuote(ctx, tx, contract, pinned)

			return err
		})
	})
	if err != nil {
		return ActivationQuote{}, err
	}

	return quote, nil
}
