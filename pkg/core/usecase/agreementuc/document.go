package agreementuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
)

// MaxDocumentBytes bounds one stored agreement document read.
const MaxDocumentBytes = 64 << 20

var errAgreementDocumentDigestMismatch = errors.New("stored document does not match its recorded digest")

// Document is the immutable stored document of an agreement.
type Document struct {
	// Agreement is the agreement the document belongs to.
	Agreement model.Agreement

	// ContentType is the media type of Content.
	ContentType string

	// SHA256 is the lowercase hex digest of Content, verified on read.
	SHA256 string

	// Content is the exact stored document bytes.
	Content []byte
}

func (uc *UseCase) readIssuedDocument(ctx context.Context, op string, agreement model.Agreement) (Document, error) {
	if agreement.DocumentStorageKey == "" || agreement.DocumentSHA256 == "" {
		return Document{}, cerr.ResourceNotFound(fmt.Errorf("%s: agreement has no document", op))
	}

	body, _, err := uc.store.Get(ctx, agreement.DocumentStorageKey)
	if err != nil {
		if errors.Is(err, objectstorage.ErrNotFound) {
			return Document{}, cerr.InternalError(fmt.Errorf("%s: stored document is missing: %w", op, err))
		}

		return Document{}, cerr.ServiceUnavailable(fmt.Errorf("%s: read document: %w", op, err))
	}

	defer func() { _ = body.Close() }()

	content, err := io.ReadAll(io.LimitReader(body, MaxDocumentBytes+1))
	if err != nil {
		return Document{}, cerr.ServiceUnavailable(fmt.Errorf("%s: read document body: %w", op, err))
	}

	if int64(len(content)) > MaxDocumentBytes {
		return Document{}, cerr.InternalError(fmt.Errorf("%s: stored document exceeds %d bytes", op, MaxDocumentBytes))
	}

	digest := sha256.Sum256(content)
	if hex.EncodeToString(digest[:]) != agreement.DocumentSHA256 {
		return Document{}, cerr.InternalError(fmt.Errorf("%s: %w", op, errAgreementDocumentDigestMismatch))
	}

	return Document{
		Agreement:   agreement,
		ContentType: agreement.DocumentContentType,
		SHA256:      agreement.DocumentSHA256,
		Content:     content,
	}, nil
}
