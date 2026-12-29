// Package noop disables CollectionPayment v1 (FC target draft) without simulating a payment.
package noop

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
)

type Client struct{}

var _ external.Client = (*Client)(nil)

func New() *Client { return &Client{} }
func (c *Client) Prepare(context.Context, collectionpayment.Plan, string) (external.Result, error) {
	return external.Result{}, fmt.Errorf("Financial Core CollectionPayment v1 (FC target draft) is disabled")
}
func (c *Client) Start(context.Context, string, string, string, external.ReturnURLs, int64) (external.Result, error) {
	return external.Result{}, fmt.Errorf("Financial Core CollectionPayment v1 (FC target draft) is disabled")
}
func (c *Client) GetByID(context.Context, string) (external.Result, error) {
	return external.Result{}, fmt.Errorf("Financial Core CollectionPayment v1 (FC target draft) is disabled")
}
func (c *Client) GetBySource(context.Context, uuid.UUID) (external.Result, error) {
	return external.Result{}, fmt.Errorf("Financial Core CollectionPayment v1 (FC target draft) is disabled")
}

func (c *Client) ReleaseUnstarted(context.Context, external.ReleaseInput) (external.ReleaseReceipt, error) {
	return external.ReleaseReceipt{}, fmt.Errorf("Financial Core CollectionPayment v1 is disabled")
}
func (c *Client) AdmitCollectionSepRetry(context.Context, external.AdmitSepRetryInput) (external.SepRetryAdmission, error) {
	return external.SepRetryAdmission{}, fmt.Errorf("Financial Core CollectionPayment v1 is disabled")
}
func (c *Client) StartCollectionSepReplacement(context.Context, external.StartSepReplacementInput) (external.ReplacementReceipt, error) {
	return external.ReplacementReceipt{}, fmt.Errorf("Financial Core CollectionPayment v1 is disabled")
}

func (c *Client) ExpectedSnapshotFingerprint(collectionpayment.Plan) (string, error) {
	return "", fmt.Errorf("Financial Core CollectionPayment v1 is disabled")
}
