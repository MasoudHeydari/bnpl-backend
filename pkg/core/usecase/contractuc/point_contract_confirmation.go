package contractuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type pointFinancialConfirmationWriter interface {
	ClaimPointFinancialConfirmation(context.Context, repo.Tx, model.PointCheckoutFinancialConfirmation) (model.PointCheckoutFinancialConfirmation, error)
}
