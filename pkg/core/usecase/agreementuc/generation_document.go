package agreementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/pdf"
)

type storedDocument struct {
	storageKey     string
	sha256         string
	snapshotDigest string
}

// generationSnapshotDigest binds the artifact to all rendered facts, the
// exact published template HTML, and the persisted generation reservation.
func generationSnapshotDigest(reservation generation) (string, error) {
	draft := reservation.draft
	party, err := decodeSnapshot(draft.PartySnapshot)
	if err != nil {
		return "", err
	}

	terms, err := decodeSnapshot(draft.TermsSnapshot)
	if err != nil {
		return "", err
	}

	return commandreceipt.Fingerprint(struct {
		Draft       model.Agreement
		Party       map[string]any
		Terms       map[string]any
		Code        string
		Body        string
		Fingerprint string
	}{
		Draft: model.Agreement{
			ID:                      draft.ID,
			AgreementType:           draft.AgreementType,
			TemplateID:              draft.TemplateID,
			TemplateVersion:         draft.TemplateVersion,
			PartyType:               draft.PartyType,
			MerchantProfileID:       draft.MerchantProfileID,
			AcceptancePointID:       draft.AcceptancePointID,
			MasterAgreementID:       draft.MasterAgreementID,
			BusinessPartnerID:       draft.BusinessPartnerID,
			ChangeKind:              draft.ChangeKind,
			PredecessorID:           draft.PredecessorID,
			CreatedAt:               draft.CreatedAt,
			CreatedBy:               draft.CreatedBy,
			GuaranteedLimitMinor:    draft.GuaranteedLimitMinor,
			GuaranteedLimitCurrency: draft.GuaranteedLimitCurrency,
			ValidFrom:               draft.ValidFrom,
			ValidTo:                 draft.ValidTo,
			RequiredAcceptanceCount: draft.RequiredAcceptanceCount,
		},
		Party: party, Terms: terms, Code: reservation.template.Code, Body: reservation.version.HTMLBody, Fingerprint: draft.GenerationFingerprint,
	})
}

// renderAndStore reuses a previously uploaded immutable artifact whenever
// possible. A reserved draft is the durable recovery reference even if the
// process dies before it can record the finalized document.
func (uc *UseCase) renderAndStore(ctx context.Context, reservation generation) (storedDocument, error) {
	digest, err := generationSnapshotDigest(reservation)
	if err != nil {
		return storedDocument{}, err
	}

	key := "agreements/" + reservation.draft.ID.String() + "/issued.pdf"
	doc, err := uc.readReservedArtifact(ctx, key, digest)
	if err == nil {
		return doc, nil
	}

	if !errors.Is(err, objectstorage.ErrNotFound) {
		return storedDocument{}, err
	}

	const op = "agreementuc.renderAndStore"
	html, err := renderAgreementHTML(
		op,
		reservation.template,
		reservation.version,
		reservation.draft,
		reservation.draft.CreatedAt,
	)
	if err != nil {
		return storedDocument{}, err
	}

	content, err := uc.renderer.RenderHTML(ctx, html)
	if err != nil {
		if errors.Is(err, pdf.ErrUnavailable) {
			return storedDocument{}, cerr.PDFRendererUnavailable(fmt.Errorf("%s: render: %w", op, err))
		}

		return storedDocument{}, cerr.ServiceUnavailable(fmt.Errorf("%s: render: %w", op, err))
	}

	if !completeAgreementPDF(content) {
		return storedDocument{}, cerr.InternalError(fmt.Errorf("%s: renderer returned an invalid or incomplete PDF", op))
	}

	hash := sha256.Sum256(content)
	sum := hex.EncodeToString(hash[:])
	_, err = uc.store.PutIfAbsent(
		ctx,
		key,
		bytes.NewReader(content),
		int64(len(content)),
		objectstorage.PutOptions{
			ContentType: pdfContentType,
			Metadata:    map[string]string{"sha256": sum, "agreement-snapshot-sha256": digest},
		},
	)
	if err != nil && !errors.Is(err, objectstorage.ErrExists) {
		return storedDocument{}, cerr.ServiceUnavailable(fmt.Errorf("%s: store agreement document: %w", op, err))
	}

	// Verify bytes even on a successful PUT. A concurrent renderer need not
	// produce bit-identical bytes: the first validated immutable object wins.
	return uc.readReservedArtifact(ctx, key, digest)
}

func (uc *UseCase) readReservedArtifact(ctx context.Context, key, snapshotDigest string) (storedDocument, error) {
	const op = "agreementuc.UseCase.readReservedArtifact"

	body, info, err := uc.store.Get(ctx, key)
	if errors.Is(err, objectstorage.ErrNotFound) {
		return storedDocument{}, err
	}

	if err != nil {
		return storedDocument{}, cerr.ServiceUnavailable(fmt.Errorf("%s: read reserved agreement artifact: %w", op, err))
	}

	defer func() { _ = body.Close() }()

	if info.ContentType != pdfContentType || info.Size <= 0 || info.Size > MaxDocumentBytes ||
		info.Metadata["agreement-snapshot-sha256"] != snapshotDigest {
		return storedDocument{}, cerr.InternalError(errors.New("reserved agreement artifact metadata does not match its snapshot"))
	}

	content, err := io.ReadAll(io.LimitReader(body, MaxDocumentBytes+1))
	if err != nil {
		return storedDocument{}, cerr.ServiceUnavailable(fmt.Errorf("%s: read reserved agreement bytes: %w", op, err))
	}

	hash := sha256.Sum256(content)
	sum := hex.EncodeToString(hash[:])
	if sum != info.Metadata["sha256"] {
		return storedDocument{}, cerr.InternalError(errAgreementDocumentDigestMismatch)
	}

	if int64(len(content)) != info.Size || !completeAgreementPDF(content) {
		return storedDocument{}, cerr.InternalError(errors.New("reserved agreement PDF failed content verification"))
	}

	return storedDocument{storageKey: key, sha256: sum, snapshotDigest: snapshotDigest}, nil
}

func completeAgreementPDF(content []byte) bool {
	if len(content) < 32 || len(content) > MaxDocumentBytes || !bytes.HasPrefix(content, []byte("%PDF-")) {
		return false
	}

	trimmed := bytes.TrimSpace(content)
	// A transport may return the start of a PDF with a successful status.
	// Require its trailer and an in-range cross-reference offset.
	end := bytes.LastIndex(trimmed, []byte("startxref"))
	if end < 0 || !bytes.HasSuffix(trimmed, []byte("%%EOF")) {
		return false
	}

	var offset int
	n, err := fmt.Sscanf(string(trimmed[end:]), "startxref\n%d\n%%%%EOF", &offset)
	if err != nil || n != 1 || offset < 8 || offset >= end {
		return false
	}

	xref := trimmed[offset:end]
	if bytes.HasPrefix(xref, []byte("xref")) {
		trailer := bytes.LastIndex(xref, []byte("trailer"))
		return trailer > 4 && bytes.Contains(xref[trailer:], []byte("/Root"))
	}

	// Some renderers emit a cross-reference stream rather than a table.
	// The offset must identify that stream's indirect object, not arbitrary
	// bytes elsewhere in the delivered document.
	var objectID, generation int
	prefix := xref[:min(1024, len(xref))]
	var kind string
	n, err = fmt.Sscanf(
		string(prefix),
		"%d %d %s",
		&objectID,
		&generation,
		&kind,
	)
	return err == nil && n == 3 && objectID > 0 && generation >= 0 && kind == "obj" &&
		bytes.Contains(prefix, []byte("/XRef")) && bytes.Contains(prefix, []byte("/Root"))
}
