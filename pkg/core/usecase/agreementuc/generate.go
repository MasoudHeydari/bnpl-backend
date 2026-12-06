package agreementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/pdf"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GenerateInput describes an agreement to generate from an active template.
type GenerateInput struct {
	// CommandID is the caller-supplied idempotency token.
	CommandID uuid.UUID

	// TemplateCode selects the active template; its current published version
	// is used.
	TemplateCode string

	// AgreementType is the legal purpose; it must match the template.
	AgreementType model.AgreementType

	// MerchantProfileID is the party of a merchant agreement.
	MerchantProfileID *model.MerchantProfileID

	// BusinessPartnerID is the party of a business partner agreement.
	BusinessPartnerID *model.BusinessPartnerID

	// PartySnapshot and TermsSnapshot freeze the facts rendered into the
	// document. They must be JSON objects; empty means {}.
	PartySnapshot json.RawMessage
	TermsSnapshot json.RawMessage

	// GuaranteedLimitMinor is the guarantee ceiling; positive for guarantee
	// agreements, zero otherwise.
	GuaranteedLimitMinor uint64

	// GuaranteedLimitCurrency is the guarantee currency; defaults to IRR.
	GuaranteedLimitCurrency model.Currency

	// ValidFrom and ValidTo bound the agreement.
	ValidFrom *time.Time
	ValidTo   *time.Time

	// RequiredAcceptanceCount is the number of distinct signers required.
	RequiredAcceptanceCount int

	// Actor is the authenticated administrator generating the agreement.
	Actor model.SubjectID
}

// GenerateAgreement renders the active template version into a PDF, stores it
// once, and creates a pending_acceptance agreement carrying the document
// SHA-256. The command is idempotent: replaying the same command id returns the
// original agreement without rendering again, and reusing it for different
// inputs is an idempotency conflict.
//
// Rendering and the object write happen outside the database transaction. A
// crash between the write and the commit can leave an unreferenced blob, which
// is harmless because keys are unique and never overwritten.
func (uc *UseCase) GenerateAgreement(ctx context.Context, input GenerateInput) (Output, error) {
	const op = "agreementuc.UseCase.GenerateAgreement"

	input.TemplateCode = strings.TrimSpace(input.TemplateCode)

	if input.GuaranteedLimitCurrency == "" {
		input.GuaranteedLimitCurrency = model.IRRCurrency
	}

	err := validateGenerateInput(op, input)
	if err != nil {
		return Output{}, err
	}

	party, err := generateParty(op, input)
	if err != nil {
		return Output{}, err
	}

	partySnapshot, err := compactSnapshot(op, "party snapshot", input.PartySnapshot)
	if err != nil {
		return Output{}, err
	}

	termsSnapshot, err := compactSnapshot(op, "terms snapshot", input.TermsSnapshot)
	if err != nil {
		return Output{}, err
	}

	key, fingerprint, err := uc.identity(command{
		action:    "generate",
		targetID:  party,
		commandID: input.CommandID,
		parts: []string{
			input.AgreementType.String(),
			input.TemplateCode,
			string(partySnapshot),
			string(termsSnapshot),
			strconv.FormatUint(input.GuaranteedLimitMinor, 10),
			input.GuaranteedLimitCurrency.String(),
			formatOptionalTime(input.ValidFrom),
			formatOptionalTime(input.ValidTo),
			strconv.Itoa(input.RequiredAcceptanceCount),
		},
	})
	if err != nil {
		return Output{}, err
	}

	var (
		replay      Output
		replayed    bool
		templateRow model.AgreementTemplate
		versionRow  model.AgreementTemplateVersion
	)

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		decisionQ := uc.decisions.Conn(conn)
		agreementQ := uc.agreements.Conn(conn)

		existing, found, err := findReplay(ctx, decisionQ, key, fingerprint)
		if err != nil {
			return err
		}

		if found {
			agreement, err := agreementQ.GetByID(ctx, model.AgreementID(existing.TargetID))
			if err != nil {
				return fmt.Errorf("%s: load replayed agreement: %w", op, err)
			}

			replay = Output{Agreement: agreement, Decision: &existing, Replayed: true}
			replayed = true

			return nil
		}

		templateRow, err = agreementQ.GetTemplateByCode(ctx, input.TemplateCode)
		if err != nil {
			return fmt.Errorf("%s: load template: %w", op, err)
		}

		if templateRow.Status != model.ActiveAgreementTemplateStatus || templateRow.CurrentVersion <= 0 {
			return cerr.Conflict(fmt.Errorf("%s: template %q is not active", op, templateRow.Code))
		}

		if templateRow.AgreementType != input.AgreementType {
			return cerr.InvalidArgument(
				fmt.Errorf(
					"%s: template %q is for %s agreements, not %s",
					op,
					templateRow.Code,
					templateRow.AgreementType,
					input.AgreementType,
				),
			)
		}

		versionRow, err = agreementQ.GetTemplateVersion(ctx, templateRow.ID, templateRow.CurrentVersion)
		if err != nil {
			return fmt.Errorf("%s: load template version: %w", op, err)
		}

		if !versionRow.IsPublished() {
			return cerr.Conflict(fmt.Errorf("%s: template version %d is not published", op, versionRow.Version))
		}

		return nil
	})
	if err != nil {
		return Output{}, err
	}

	if replayed {
		return replay, nil
	}

	now := uc.clock.Now().UTC()

	candidate := model.Agreement{
		AgreementType:           input.AgreementType,
		TemplateID:              templateRow.ID,
		TemplateVersion:         versionRow.Version,
		PartyType:               input.AgreementType.PartyType(),
		MerchantProfileID:       input.MerchantProfileID,
		BusinessPartnerID:       input.BusinessPartnerID,
		Status:                  model.DraftAgreementStatus,
		PartySnapshot:           partySnapshot,
		TermsSnapshot:           termsSnapshot,
		GuaranteedLimitMinor:    input.GuaranteedLimitMinor,
		GuaranteedLimitCurrency: input.GuaranteedLimitCurrency,
		ValidFrom:               input.ValidFrom,
		ValidTo:                 input.ValidTo,
		RequiredAcceptanceCount: input.RequiredAcceptanceCount,
		CreatedBy:               input.Actor,
	}

	err = candidate.Validate()
	if err != nil {
		return Output{}, mapDomainError(fmt.Errorf("%s: %w", op, err))
	}

	document, err := uc.renderAndStore(ctx, op, templateRow, versionRow, candidate, now)
	if err != nil {
		return Output{}, err
	}

	var output Output

	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		agreementQ := uc.agreements.Tx(tx)
		decisionQ := uc.decisions.Tx(tx)

		existing, found, err := findReplay(ctx, decisionQ, key, fingerprint)
		if err != nil {
			return err
		}

		if found {
			agreement, err := agreementQ.GetByID(ctx, model.AgreementID(existing.TargetID))
			if err != nil {
				return fmt.Errorf("%s: load replayed agreement: %w", op, err)
			}

			output = Output{Agreement: agreement, Decision: &existing, Replayed: true}

			return nil
		}

		created, err := agreementQ.Create(ctx, repo.CreateAgreementParams{
			AgreementType:           candidate.AgreementType,
			TemplateID:              candidate.TemplateID,
			TemplateVersion:         candidate.TemplateVersion,
			PartyType:               candidate.PartyType,
			MerchantProfileID:       candidate.MerchantProfileID,
			BusinessPartnerID:       candidate.BusinessPartnerID,
			Status:                  model.DraftAgreementStatus,
			PartySnapshot:           candidate.PartySnapshot,
			TermsSnapshot:           candidate.TermsSnapshot,
			GuaranteedLimitMinor:    candidate.GuaranteedLimitMinor,
			GuaranteedLimitCurrency: candidate.GuaranteedLimitCurrency,
			ValidFrom:               candidate.ValidFrom,
			ValidTo:                 candidate.ValidTo,
			RequiredAcceptanceCount: candidate.RequiredAcceptanceCount,
			CreatedBy:               candidate.CreatedBy,
			CreatedAt:               now,
		})
		if err != nil {
			return fmt.Errorf("%s: create agreement: %w", op, err)
		}

		_, err = agreementQ.UpdateDocument(ctx, repo.UpdateAgreementDocumentParams{
			ID:                  created.ID,
			DocumentStorageKey:  document.storageKey,
			DocumentSHA256:      document.sha256,
			DocumentContentType: pdfContentType,
			UpdatedAt:           now,
		})
		if err != nil {
			return fmt.Errorf("%s: record document: %w", op, err)
		}

		decision, err := recordDecision(ctx, decisionQ, decisionSpec{
			decisionType: model.EligibilityDecisionType,
			targetID:     created.ID,
			outcome:      model.ConditionalDecisionOutcome,
			reasonCodes:  []string{model.AgreementGeneratedDecisionReason},
			actorID:      input.Actor.UUID(),
			key:          key,
			fingerprint:  fingerprint,
			now:          now,
		})
		if err != nil {
			return err
		}

		pending, err := agreementQ.UpdateStatus(
			ctx,
			created.ID,
			model.PendingAcceptanceAgreementStatus,
			&decision.ID,
			now,
		)
		if err != nil {
			return fmt.Errorf("%s: mark pending acceptance: %w", op, err)
		}

		output = Output{Agreement: pending, Decision: &decision}

		return nil
	})
	if err != nil {
		return Output{}, err
	}

	return output, nil
}

// storedDocument is the evidence of a stored agreement document.
type storedDocument struct {
	storageKey string
	sha256     string
}

// renderAndStore renders the agreement HTML to PDF and writes it once. A
// disabled object store fails closed.
func (uc *UseCase) renderAndStore(
	ctx context.Context,
	op string,
	templateRow model.AgreementTemplate,
	version model.AgreementTemplateVersion,
	agreement model.Agreement,
	now time.Time,
) (storedDocument, error) {
	html, err := renderAgreementHTML(op, templateRow, version, agreement, now)
	if err != nil {
		return storedDocument{}, err
	}

	content, err := uc.renderer.RenderHTML(ctx, html)
	if err != nil {
		if errors.Is(err, pdf.ErrUnavailable) {
			return storedDocument{}, cerr.PDFRendererUnavailable(fmt.Errorf("%s: render pdf: %w", op, err))
		}

		return storedDocument{}, cerr.ServiceUnavailable(fmt.Errorf("%s: render pdf: %w", op, err))
	}

	if !bytes.HasPrefix(content, []byte("%PDF-")) {
		return storedDocument{}, cerr.InternalError(fmt.Errorf("%s: renderer returned a non-PDF document", op))
	}

	digest := sha256.Sum256(content)
	sum := hex.EncodeToString(digest[:])
	storageKey := "agreements/" + uc.idGenerator.Generate() + "/" + sum + ".pdf"

	_, err = uc.store.PutIfAbsent(
		ctx,
		storageKey,
		bytes.NewReader(content),
		int64(len(content)),
		objectstorage.PutOptions{
			ContentType: pdfContentType,
			Metadata:    map[string]string{"sha256": sum},
		},
	)
	if err != nil {
		return storedDocument{}, uc.mapStoreWriteError(ctx, op, storageKey, int64(len(content)), err)
	}

	return storedDocument{storageKey: storageKey, sha256: sum}, nil
}

// mapStoreWriteError classifies an object write failure. An already existing
// key with the expected size is the benign result of a replayed write.
func (uc *UseCase) mapStoreWriteError(
	ctx context.Context,
	op string,
	storageKey string,
	size int64,
	err error,
) error {
	if errors.Is(err, objectstorage.ErrDisabled) {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: object storage is disabled: %w", op, err))
	}

	if errors.Is(err, objectstorage.ErrExists) {
		info, headErr := uc.store.Head(ctx, storageKey)
		if headErr != nil {
			return cerr.ServiceUnavailable(fmt.Errorf("%s: verify existing document: %w", op, headErr))
		}

		if info.Size != size {
			return cerr.InternalError(fmt.Errorf("%s: existing document at key differs in size", op))
		}

		return nil
	}

	return cerr.ServiceUnavailable(fmt.Errorf("%s: store document: %w", op, err))
}

func validateGenerateInput(op string, input GenerateInput) error {
	if input.CommandID == uuid.Nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: command id is required", op))
	}

	if input.Actor.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: actor is required", op))
	}

	if input.TemplateCode == "" {
		return cerr.InvalidArgument(fmt.Errorf("%s: template code is required", op))
	}

	if !input.AgreementType.IsValid() {
		return cerr.InvalidArgument(fmt.Errorf("%s: %w: %q", op, model.ErrInvalidAgreementType, input.AgreementType))
	}

	return nil
}

// generateParty returns the polymorphic party identifier of the input.
func generateParty(op string, input GenerateInput) (uuid.UUID, error) {
	switch input.AgreementType.PartyType() {
	case model.MerchantAgreementPartyType:
		if input.MerchantProfileID == nil || input.MerchantProfileID.IsZero() || input.BusinessPartnerID != nil {
			return uuid.Nil, cerr.InvalidArgument(
				fmt.Errorf("%s: merchant agreement requires only a merchant profile id", op),
			)
		}

		return input.MerchantProfileID.UUID(), nil

	case model.BusinessPartnerAgreementPartyType:
		if input.BusinessPartnerID == nil || input.BusinessPartnerID.IsZero() || input.MerchantProfileID != nil {
			return uuid.Nil, cerr.InvalidArgument(
				fmt.Errorf("%s: business partner agreement requires only a business partner id", op),
			)
		}

		return input.BusinessPartnerID.UUID(), nil

	default:
		return uuid.Nil, cerr.InvalidArgument(fmt.Errorf("%s: unknown party type", op))
	}
}

// compactSnapshot validates a snapshot as a JSON object and returns its
// compact form so equal snapshots always fingerprint equally.
func compactSnapshot(op string, field string, raw json.RawMessage) (json.RawMessage, error) {
	raw = snapshotOrEmpty(raw)

	if !json.Valid(raw) {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: %s is not valid JSON", op, field))
	}

	_, err := decodeSnapshot(raw)
	if err != nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: %s: %w", op, field, err))
	}

	var compact bytes.Buffer

	err = json.Compact(&compact, raw)
	if err != nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: %s: %w", op, field, err))
	}

	return compact.Bytes(), nil
}
