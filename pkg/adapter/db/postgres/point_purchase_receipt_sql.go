package postgres

import "fmt"

// PointUpfrontReceivedSQL reports the actually applied successful upfront
// attempt, not the contractual payable-now amount. The contract alias is a
// fixed internal SQL alias supplied by a repository, never request data.
// Ambiguous/missing evidence remains SQL NULL. A recognized zero-upfront
// contract has no initial payment to receive.
func PointUpfrontReceivedSQL(contractAlias string) string {
	return fmt.Sprintf(`CASE WHEN %[1]s.payable_now_amount_minor = 0 THEN 0
        ELSE (SELECT CASE WHEN count(*)=1 THEN max(pa.amount_minor) ELSE NULL END
            FROM payment_attempts pa
            WHERE pa.contract_id=%[1]s.id AND pa.purpose='checkout_first_installment'
              AND pa.state='succeeded' AND pa.financial_paid_at IS NOT NULL AND pa.applied_at IS NOT NULL
              AND ((%[1]s.successful_financial_payment_attempt_id IS NOT NULL
                    AND pa.financial_payment_attempt_id=%[1]s.successful_financial_payment_attempt_id)
                OR (%[1]s.successful_financial_payment_attempt_id IS NULL
                    AND %[1]s.financial_payment_intent_id IS NOT NULL
                    AND pa.financial_payment_intent_id=%[1]s.financial_payment_intent_id))) END`, contractAlias)
}
