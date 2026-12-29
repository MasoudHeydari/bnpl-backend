// Package grpc implements the official FinancingCancellationService contract.
package grpc

import (
	"context"
	"fmt"
	"strings"
	"time"

	commonpb "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	pb "github.com/parstis/bnpl-backend/gen/proto/financial/financingcancellation/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var _ contractcancellation.Client = (*Client)(nil)

type Client struct {
	api     pb.FinancingCancellationServiceClient
	timeout time.Duration
}

func New(conn *grpcclient.ClientConn, timeout time.Duration) (*Client, error) {
	if conn == nil || timeout <= 0 {
		return nil, fmt.Errorf("financing cancellation: connection and positive timeout required")
	}
	return &Client{api: pb.NewFinancingCancellationServiceClient(conn), timeout: timeout}, nil
}

func (c *Client) rpc(ctx context.Context) (context.Context, context.CancelFunc, error) {
	id := strings.TrimSpace(trace.CorrelationID(ctx))
	if id == "" {
		return ctx, func() {}, fmt.Errorf("correlation id is required for FinancingCancellation RPC")
	}
	child, cancel := context.WithTimeout(metadata.AppendToOutgoingContext(ctx, "x-correlation-id", id), c.timeout)
	return child, cancel, nil
}

func source(cmd contractcancellation.FinancingCancellationCommand) *commonpb.BusinessSourceReference {
	version := cmd.SourceVersion
	return &commonpb.BusinessSourceReference{Type: cmd.SourceType, Id: cmd.SourceID, Version: &version}
}

func (c *Client) ApplyFinancingCancellation(ctx context.Context, cmd contractcancellation.FinancingCancellationCommand) (contractcancellation.FinancingCancellationReceipt, error) {
	if err := cmd.Validate(); err != nil {
		return contractcancellation.FinancingCancellationReceipt{}, err
	}
	ctx, cancel, err := c.rpc(ctx)
	if err != nil {
		return contractcancellation.FinancingCancellationReceipt{}, err
	}
	defer cancel()
	reply, err := c.api.ApplyFinancingCancellation(ctx, &pb.ApplyFinancingCancellationRequest{Source: source(cmd), MerchantEntitlementId: cmd.MerchantEntitlementID})
	if err != nil {
		return contractcancellation.FinancingCancellationReceipt{}, rpcError(err, false)
	}
	return receipt(cmd, reply)
}

func (c *Client) GetFinancingCancellationStatus(ctx context.Context, cmd contractcancellation.FinancingCancellationCommand) (contractcancellation.FinancingCancellationReceipt, error) {
	if err := cmd.Validate(); err != nil {
		return contractcancellation.FinancingCancellationReceipt{}, err
	}
	ctx, cancel, err := c.rpc(ctx)
	if err != nil {
		return contractcancellation.FinancingCancellationReceipt{}, err
	}
	defer cancel()
	reply, err := c.api.GetFinancingCancellationStatus(ctx, &pb.GetFinancingCancellationStatusRequest{Source: source(cmd), MerchantEntitlementId: cmd.MerchantEntitlementID})
	if err != nil {
		return contractcancellation.FinancingCancellationReceipt{}, rpcError(err, true)
	}
	return receipt(cmd, reply)
}

func receipt(cmd contractcancellation.FinancingCancellationCommand, p *pb.FinancingCancellationReceipt) (contractcancellation.FinancingCancellationReceipt, error) {
	var zero contractcancellation.FinancingCancellationReceipt
	if p == nil || p.CommittedAt == nil || p.CommittedAt.CheckValid() != nil || p.DebtAdjustment == nil ||
		p.DebtAdjustment.ReducedPrincipal == nil || p.DebtAdjustment.ReducedPrincipal.AmountMinor < 0 {
		return zero, contractcancellation.Ambiguous(fmt.Errorf("missing or malformed committed cancellation receipt"))
	}
	debt := p.DebtAdjustment.ReducedPrincipal
	r := contractcancellation.FinancingCancellationReceipt{
		CancellationID: p.CancellationId, MerchantEntitlementID: p.MerchantEntitlementId, CommittedAt: p.CommittedAt.AsTime().UTC(),
		DebtAdjustment: contractcancellation.CancellationDebtAdjustment{AdjustmentID: p.DebtAdjustment.AdjustmentId, Currency: model.Currency(debt.Currency), PrincipalMinor: uint64(debt.AmountMinor)},
	}
	if w := p.WalletRefund; w != nil {
		if w.RefundedAmount == nil || w.WalletBalanceAfter == nil || w.RefundedAmount.AmountMinor < 0 ||
			w.WalletBalanceAfter.AmountMinor < 0 || w.RefundedAmount.Currency != w.WalletBalanceAfter.Currency {
			return zero, contractcancellation.Ambiguous(fmt.Errorf("malformed cancellation wallet refund receipt"))
		}
		r.WalletRefund = &contractcancellation.CancellationWalletRefund{WalletPostingID: w.WalletPostingId, Currency: model.Currency(w.RefundedAmount.Currency), RefundedMinor: uint64(w.RefundedAmount.AmountMinor), WalletBalanceAfterMinor: uint64(w.WalletBalanceAfter.AmountMinor)}
	}
	if err := r.Validate(cmd); err != nil {
		return zero, contractcancellation.Ambiguous(err)
	}
	return r, nil
}

// Only the exact structured Get receipt_not_found permits an exact Apply
// retry. It is never proof that an earlier operation did not commit.
func rpcError(err error, get bool) error {
	s := status.Convert(err)
	// Match only documented, structured Financial ErrorInfo with its code.
	// Never expose arbitrary upstream text or infer rollback from a denial.
	prefix := "financial.financing_cancellation."
	for _, d := range s.Details() {
		info, ok := d.(*errdetails.ErrorInfo)
		if !ok || info.Domain != "financial" || !strings.HasPrefix(info.Reason, prefix) {
			continue
		}
		reason := strings.TrimPrefix(info.Reason, prefix)
		switch s.Code() {
		case codes.NotFound:
			if get && reason == "receipt_not_found" {
				return contractcancellation.ErrReceiptNotFound
			}
			if reason == "entitlement_not_verified" {
				return contractcancellation.Ambiguous(fmt.Errorf("%s", info.Reason))
			}
		case codes.AlreadyExists:
			if reason == "already_cancelled" || reason == "operation_conflict" {
				return contractcancellation.Ambiguous(fmt.Errorf("%s", info.Reason))
			}
		case codes.FailedPrecondition:
			switch reason {
			case "repayment_activity_exists", "prior_reversal_exists", "merchant_funds_unavailable",
				"repayment_history_unknown", "receipt_not_verified", "wallet_refund_evidence_unverified", "entitlement_changed",
				"wallet_refund_not_supported", "wallet_refund_destination_unapproved", "wallet_refund_capacity_unavailable":
				return contractcancellation.Ambiguous(fmt.Errorf("%s", info.Reason))
			}
		case codes.Unavailable:
			if reason == "operation_in_progress" || reason == "outcome_unavailable" {
				return contractcancellation.Retryable(fmt.Errorf("%s", info.Reason))
			}
		}
	}

	switch s.Code() {
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
		return contractcancellation.Retryable(fmt.Errorf("financing cancellation RPC: %s", s.Code()))
	default:
		// A denial, missing entitlement, or conflict does not prove rollback.
		return contractcancellation.Ambiguous(fmt.Errorf("financing cancellation RPC requires reconciliation: %s", s.Code()))
	}
}
