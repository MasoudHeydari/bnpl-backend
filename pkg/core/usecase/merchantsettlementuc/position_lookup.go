package merchantsettlementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PositionLookupIntent binds the read to the same entitlement and merchant as
// the sale. FC, not the caller, owns the position scope and boundary.
type PositionLookupIntent struct {
	ContractID    model.ContractID
	MerchantID    model.ExternalMerchantID
	EntitlementID model.ExternalMerchantEntitlementID
}

// PositionLookupEvidence carries the exact entitlement read and FC observation.
// The consumer persists this alongside its immutable dispatch command; it is
// not an ActivateNewPosition receipt and cannot by itself authorize a payout.
type PositionLookupEvidence struct {
	Intent PositionLookupIntent
	Result extmerchantsettlement.PositionLookupResult
}

// LookupPosition checks the recognized entitlement before querying FC. It does
// not send any financial write, mutate a Position or infer tenant/boundary.
func (w *SettlementLifecycle) LookupPosition(ctx context.Context, intent PositionLookupIntent) (PositionLookupEvidence, error) {
	const op = "merchantsettlementuc.LookupPosition"

	if intent.ContractID.IsZero() || intent.MerchantID.IsZero() || intent.EntitlementID.IsZero() {
		return PositionLookupEvidence{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement position lookup identity", op))
	}

	err := commandreceipt.RequireFinancialPrerequisites(ctx, w.pool, w.executions, []commandreceipt.ExecutionPrerequisite{
		commandreceipt.MerchantEntitlementPrerequisite(intent.ContractID, intent.MerchantID, intent.EntitlementID, nil, ""),
	})
	if err != nil {
		return PositionLookupEvidence{}, err
	}

	out, err := w.client.LookupSettlementPosition(ctx, intent.EntitlementID)
	if err != nil {
		return PositionLookupEvidence{}, err
	}

	if !out.IsValid() {
		return PositionLookupEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid lookup outcome", op))
	}

	return PositionLookupEvidence{Intent: intent, Result: out}, nil
}
