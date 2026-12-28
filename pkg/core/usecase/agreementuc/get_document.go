package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetDocument returns the historical blob stored when the agreement was
// generated. It never re-renders: later template changes cannot alter it. The
// bytes are verified against the recorded SHA-256 before they are returned.
func (uc *UseCase) GetDocument(ctx context.Context, id model.AgreementID) (Document, error) {
	const op = "agreementuc.UseCase.GetDocument"

	if id.IsZero() {
		return Document{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", op))
	}

	var agreement model.Agreement

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		agreement, err = agreementQ.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: load agreement: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return Document{}, err
	}

	return uc.readIssuedDocument(ctx, op, agreement)
}
