package repaymentbatchuc

import (
	"encoding/json"
	"fmt"
	"sort"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// collectionSettlementEvidence keeps the primary applied receipt and exact
// allocation locators, not the transient selected attempt or its payment URL.
func collectionSettlementEvidence(result extcollection.Result) (repo.RepaymentBatchSettlementEvidence, error) {
	if !result.IsAuthoritativelySettled() {
		return repo.RepaymentBatchSettlementEvidence{}, fmt.Errorf("collection has no definitive posted accounting")
	}
	return historicalCollectionSettlementEvidence(result)
}

// historicalCollectionSettlementEvidence extracts original receipt and
// allocation facts only. It never grants authority to apply a posting again.
func historicalCollectionSettlementEvidence(result extcollection.Result) (repo.RepaymentBatchSettlementEvidence, error) {
	allocations := append([]extcollection.PostedAllocation(nil), result.PostedAllocations...)
	sort.Slice(allocations, func(i, j int) bool {
		return allocations[i].AllocationID.String() < allocations[j].AllocationID.String()
	})
	var receiptID *string
	if result.ReceiptFirstAccounting != nil {
		receiptID = &result.ReceiptFirstAccounting.ReceiptID
	}
	body, err := json.Marshal(struct {
		Receipt     *extcollection.ReceiptFirstAccounting `json:"receipt_first_accounting"`
		Allocations []extcollection.PostedAllocation      `json:"posted_allocations"`
	}{
		Receipt: result.ReceiptFirstAccounting, Allocations: allocations,
	})
	if err != nil {
		return repo.RepaymentBatchSettlementEvidence{}, err
	}
	return repo.RepaymentBatchSettlementEvidence{ReceiptID: receiptID, Payload: body}, nil
}
