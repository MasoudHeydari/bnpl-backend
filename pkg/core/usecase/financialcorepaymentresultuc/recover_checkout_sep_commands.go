package financialcorepaymentresultuc

import "context"

// RecoverCheckoutSepCommands is part of the existing payment reconciliation
// worker. The contract use case owns the exclusive checkout command journal.
func (uc *UseCase) RecoverCheckoutSepCommands(ctx context.Context, limit int) error {
	return uc.contractUC.RecoverCheckoutSepCommands(ctx, limit)
}
