package creditaccountrp

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ApplyCollectionPrincipal retains the exposure underflow guard and the
// original version increment per installment. It records each immutable
// installment_paid journal fact independently, not one aggregate ledger fact.
func (q txQueryer) ApplyCollectionPrincipal(ctx context.Context, postings []repo.CollectionInstallmentPosting, paidAt, updatedAt time.Time) error {
	const op = "creditaccountrp.ApplyCollectionPrincipal"
	accounts := make([]model.CreditAccountID, 0, len(postings))
	amounts := make([]int64, 0, len(postings))
	currencies := make([]string, 0, len(postings))
	references := make([]uuid.UUID, 0, len(postings))
	distinct := make(map[model.CreditAccountID]struct{})
	seen := make(map[model.InstallmentID]struct{})
	for _, p := range postings {
		if p.PrincipalAmountMinor == 0 {
			continue
		}
		if p.PrincipalAmountMinor > math.MaxInt64 {
			return cerr.InvalidArgument(fmt.Errorf("%s: invalid principal", op))
		}
		entry := model.CreditTransaction{
			CreditAccountID: p.CreditAccountID, Type: model.ExposureDecreasedCreditTransactionType,
			AmountMinor: p.PrincipalAmountMinor, Currency: p.Currency, Reason: model.InstallmentPaidCreditTransactionReason,
			ReferenceType: model.InstallmentCreditTransactionReferenceType, ReferenceID: p.InstallmentID.UUID(), OccurredAt: paidAt, CreatedAt: updatedAt,
		}
		if err := entry.Validate(); err != nil {
			return err
		}
		if _, ok := seen[p.InstallmentID]; ok {
			return cerr.Conflict(fmt.Errorf("%s: duplicate installment journal fact", op))
		}
		seen[p.InstallmentID] = struct{}{}
		accounts = append(accounts, p.CreditAccountID)
		amounts = append(amounts, int64(p.PrincipalAmountMinor))
		currencies = append(currencies, string(p.Currency))
		references = append(references, p.InstallmentID.UUID())
		distinct[p.CreditAccountID] = struct{}{}
	}
	if len(accounts) == 0 {
		return nil
	}
	const decrease = `WITH totals AS (
 SELECT target_account,SUM(amount)::bigint AS reduction,COUNT(*) AS increments
 FROM unnest($1::uuid[],$2::bigint[]) AS p(target_account,amount) GROUP BY target_account
) UPDATE credit_accounts SET exposure_amount_minor=exposure_amount_minor-t.reduction,version=version+t.increments,updated_at=$3
FROM totals t WHERE id=t.target_account AND exposure_amount_minor>=t.reduction`
	affected, err := q.Tx.Exec(ctx, decrease, accounts, amounts, updatedAt)
	if err != nil {
		return fmt.Errorf("%s: decrease exposure: %w", op, postgres.MapError(err))
	}
	if affected != int64(len(distinct)) {
		return cerr.Conflict(fmt.Errorf("%s: credit exposure insufficient", op))
	}
	const journal = `INSERT INTO credit_transactions (credit_account_id,type,amount_minor,currency,reason_code,reference_type,reference_id,occurred_at,created_at)
SELECT p.target_account,'exposure_decreased',p.amount,p.currency,'installment_paid','installment',p.reference_id,$5,$6
FROM unnest($1::uuid[],$2::bigint[],$3::text[],$4::uuid[]) AS p(target_account,amount,currency,reference_id)`
	affected, err = q.Tx.Exec(ctx, journal, accounts, amounts, currencies, references, paidAt, updatedAt)
	if err != nil {
		return fmt.Errorf("%s: append installment journal: %w", op, postgres.MapError(err))
	}
	if affected != int64(len(accounts)) {
		return cerr.Conflict(fmt.Errorf("%s: incomplete credit journal", op))
	}
	return nil
}
