package grpc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (c *Client) ExpectedSnapshotFingerprint(plan collectionpayment.Plan) (string, error) {
	return ExpectedSnapshotFingerprint(plan)
}

func ExpectedSnapshotFingerprint(plan collectionpayment.Plan) (string, error) {
	r, err := WirePlan(plan, "snapshot-economics")
	if err != nil {
		return "", err
	}
	return economicFingerprint(r)
}

// economicFingerprint binds all economic fields, sorting only unordered
// identity-addressed sets and removing transport idempotency/legacy alias.
func economicFingerprint(in *pb.CreateCollectionPaymentRequest) (string, error) {
	r := proto.Clone(in).(*pb.CreateCollectionPaymentRequest)
	r.IdempotencyKey = ""
	r.ProviderCode = ""
	r.ReturnUrls = nil
	if r.CustomerId != "" && r.CustomerId != r.ObligorCustomerId {
		return "", fmt.Errorf("conflicting legacy obligor")
	}
	r.CustomerId = ""
	if r.Source == nil || r.Source.GetType() != "bnpl_repayment_batch" || r.Source.Version == nil || r.Source.GetVersion() != 1 || r.PayerCustomerId == "" || r.ObligorCustomerId == "" || r.GetPaymentAmount() == nil || r.GetPaymentAmount().GetAmountMinor() <= 0 || len(r.Items) == 0 || r.Description == "" {
		return "", fmt.Errorf("incomplete collection snapshot economics")
	}
	// Unknown fields are included in deterministic serialization; they cannot
	// silently match an older locally authorized request.
	sort.Slice(r.Items, func(i, j int) bool { return r.Items[i].GetItemId() < r.Items[j].GetItemId() })
	for _, item := range r.Items {
		if item == nil {
			return "", fmt.Errorf("nil collection item")
		}
		sort.Slice(item.FundingShares, func(i, j int) bool {
			return item.FundingShares[i].GetFundingShareId() < item.FundingShares[j].GetFundingShareId()
		})
		sort.Slice(item.Components, func(i, j int) bool { return item.Components[i].GetComponentId() < item.Components[j].GetComponentId() })
		for _, component := range item.Components {
			if component == nil {
				return "", fmt.Errorf("nil collection component")
			}
			sort.Slice(component.Adjustments, func(i, j int) bool {
				return component.Adjustments[i].GetAdjustmentId() < component.Adjustments[j].GetAdjustmentId()
			})
			sort.Slice(component.Allocations, func(i, j int) bool {
				return component.Allocations[i].GetAllocationId() < component.Allocations[j].GetAllocationId()
			})
		}
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(r)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func snapshotEvidence(s *pb.CollectionPaymentSnapshot) (external.AcceptedSnapshot, error) {
	if s == nil || s.GetAcceptedAt() == nil || s.GetExpiresAt() == nil || s.GetAcceptedAt().CheckValid() != nil || s.GetExpiresAt().CheckValid() != nil || s.GetPaymentAmount() == nil || s.GetPaymentAmount().GetAmountMinor() <= 0 || s.Revision < 1 {
		return external.AcceptedSnapshot{}, fmt.Errorf("invalid FC snapshot evidence")
	}
	id, err := uuid.Parse(s.CollectionPaymentId)
	if err != nil || id == uuid.Nil || id.String() != s.CollectionPaymentId {
		return external.AcceptedSnapshot{}, fmt.Errorf("invalid collection identity")
	}
	fingerprint, err := economicFingerprint(&pb.CreateCollectionPaymentRequest{Source: s.Source, CustomerId: s.CustomerId, Items: s.Items, PaymentAmount: s.PaymentAmount, Description: s.Description, PayerCustomerId: s.PayerCustomerId, ObligorCustomerId: s.ObligorCustomerId})
	if err != nil {
		return external.AcceptedSnapshot{}, err
	}
	proof := external.AcceptedSnapshot{Fingerprint: fingerprint, AcceptedAt: s.AcceptedAt.AsTime().UTC(), ExpiresAt: s.ExpiresAt.AsTime().UTC(), AmountMinor: uint64(s.GetPaymentAmount().GetAmountMinor()), Currency: model.Currency(s.GetPaymentAmount().GetCurrency())}
	return proof, proof.Validate()
}
