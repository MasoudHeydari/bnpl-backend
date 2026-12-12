package pagination

import (
	"time"

	corepagination "github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// KeysetWindow derives the repository request for a newest-first keyset page
// and the effective page size.
//
// Repositories return at most Limit rows, so the request asks for one extra
// row to learn whether another page exists. The effective page size is capped
// at MaxLimit-1 so the extra row never exceeds the core pagination cap.
func KeysetWindow(req corepagination.KeysetRequest) (corepagination.KeysetRequest, int) {
	req.Order = corepagination.OrderDesc
	req.Normalize()

	limit := min(req.Limit, corepagination.MaxLimit-1)

	fetch := req
	fetch.Limit = limit + 1

	return fetch, limit
}

// NewKeysetPage trims the extra row fetched through KeysetWindow and builds the
// keyset page. cursor returns the id and created_at of an item for the next
// page seek position. A nil items slice is a successful empty page.
func NewKeysetPage[T any](
	items []T,
	limit int,
	cursor func(item T) (id string, createdAt time.Time),
) corepagination.KeysetPage[T] {
	if items == nil {
		items = []T{}
	}

	hasNext := len(items) > limit
	if hasNext {
		items = items[:limit]
	}

	meta := corepagination.KeysetMeta{
		PaginationType: "keyset",
		Limit:          limit,
		HasNext:        hasNext,
	}

	if hasNext && len(items) > 0 {
		id, createdAt := cursor(items[len(items)-1])
		afterCreatedAt := createdAt.UTC().Format(time.RFC3339Nano)
		meta.NextAfterID = &id
		meta.NextAfterCreatedAt = &afterCreatedAt
	}

	return corepagination.KeysetPage[T]{Data: items, Meta: meta}
}
