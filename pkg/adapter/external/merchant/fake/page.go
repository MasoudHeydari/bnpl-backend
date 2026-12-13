//go:build development

package fake

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	defaultPageSize = 50
	maxPageSize     = 100
)

// ListMerchantOutlets returns a page of Merchant-owned facts in outlet UUID order.
func (c *Client) ListMerchantOutlets(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	pageSize uint32,
	pageToken string,
) (merchant.ListOutletsResult, error) {
	if merchantID.IsZero() || pageSize > maxPageSize {
		return merchant.ListOutletsResult{}, merchant.ErrInvalidRequest
	}

	if err := ctx.Err(); err != nil {
		return merchant.ListOutletsResult{}, err
	}

	record, ok := c.merchants[merchantID]
	if !ok {
		return merchant.ListOutletsResult{}, merchant.ErrReferenceNotFound
	}

	if pageSize == 0 {
		pageSize = defaultPageSize
	}

	width := int(pageSize)
	start := 0
	if pageToken != "" {
		start = record.findPageStart(width, pageToken)
		if start == 0 {
			return merchant.ListOutletsResult{}, merchant.ErrInvalidPageToken
		}
	}

	end := min(start+width, len(record.outlets))
	result := merchant.ListOutletsResult{
		Outlets:    make([]merchant.OutletRef, 0, end-start),
		ObservedAt: record.reference.ObservedAt,
	}
	for _, outlet := range record.outlets[start:end] {
		outlet.ObservedAt = result.ObservedAt
		outlet.Presences = slices.Clone(outlet.Presences)
		result.Outlets = append(result.Outlets, outlet)
	}

	if end < len(record.outlets) {
		result.NextPageToken = record.pageToken(width, end)
	}

	return result, nil
}

func (r merchantRecord) pageToken(width, offset int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf(
		"%s:%d:%s:%d",
		r.reference.MerchantID,
		r.reference.AggregateVersion,
		r.outlets[offset-1].OutletID,
		width,
	)))

	return strconv.Itoa(offset) + "." + base64.RawURLEncoding.EncodeToString(sum[:])
}

func (r merchantRecord) findPageStart(width int, token string) int {
	index, _, found := strings.Cut(token, ".")
	if !found {
		return 0
	}

	offset, err := strconv.Atoi(index)
	if err != nil || offset <= 0 || offset >= len(r.outlets) || offset%width != 0 {
		return 0
	}

	if r.pageToken(width, offset) != token {
		return 0
	}

	return offset
}
