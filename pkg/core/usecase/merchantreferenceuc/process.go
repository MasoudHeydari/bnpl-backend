package merchantreferenceuc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessMerchantLifecycle refreshes the merchant projection and all outlets.
func (uc *UseCase) ProcessMerchantLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = true
	input.SingleOutletOnly = false
	return uc.process(ctx, input)
}

// ProcessOutletLifecycle refreshes one outlet projection.
func (uc *UseCase) ProcessOutletLifecycle(ctx context.Context, input LifecycleInput) error {
	input.InvalidateOutlets = false
	input.SingleOutletOnly = true
	return uc.process(ctx, input)
}

// ProcessParticipationLifecycle refreshes merchant + outlet projections after a
// Merchant participation wake-up. Participation itself is BNPL-owned: the event
// is only a refresh trigger, no participation snapshot is read or fenced, and no
// BNPL accounts are created.
func (uc *UseCase) ProcessParticipationLifecycle(ctx context.Context, input LifecycleInput) error {
	if input.RequestID.IsZero() {
		return fmt.Errorf("merchantreferenceuc.ProcessParticipationLifecycle: missing request ID: %w", merchant.ErrBlocked)
	}

	input.InvalidateOutlets = true
	input.SingleOutletOnly = false
	return uc.process(ctx, input)
}

func (uc *UseCase) process(ctx context.Context, input LifecycleInput) error {
	const op = "merchantreferenceuc.process"

	if input.MerchantID.IsZero() ||
		input.Event.EventID == "" ||
		input.Event.PayloadFingerprint == "" ||
		input.AggregateVersion <= 0 {
		return fmt.Errorf("%s: invalid lifecycle identity", op)
	}

	if input.SingleOutletOnly && input.OutletID.IsZero() {
		return fmt.Errorf("%s: outlet id required", op)
	}

	var alreadyProcessed bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		inboxQ := uc.inbox.Conn(conn)
		row, err := inboxQ.GetBySourceAndEventID(ctx, input.Event.SourceService, input.Event.EventID)
		if err == nil {
			if row.PayloadFingerprint != input.Event.PayloadFingerprint {
				return fmt.Errorf("%s: inbox fingerprint conflict: %w", op, merchant.ErrBlocked)
			}

			alreadyProcessed = row.Status == model.ProcessedInboxStatus
			return nil
		}

		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return err
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("%s: read inbox: %w", op, err)
	}

	if alreadyProcessed {
		return nil
	}

	// Preserve delivery evidence and detect contradictory events before the
	// live read. The legacy event counter is not an official RPC version.
	observation := repo.MerchantReferenceVersion{
		MerchantID:       input.MerchantID,
		OutletID:         input.OutletID,
		RequestID:        input.RequestID,
		Participation:    !input.RequestID.IsZero(),
		Version:          input.AggregateVersion,
		EventFingerprint: input.Event.PayloadFingerprint,
	}
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			versionsQ := uc.versions.Tx(tx)
			_, observeErr := versionsQ.Observe(ctx, observation)
			return observeErr
		})
	})
	if errors.Is(err, repo.ErrMerchantReferenceConflict) {
		return fmt.Errorf("%s: lifecycle conflict: %w", op, merchant.ErrBlocked)
	}

	if err != nil {
		return fmt.Errorf("%s: record legacy event evidence: %w", op, err)
	}

	merchantRef, err := uc.reference.GetMerchant(ctx, input.MerchantID)
	if err != nil {
		if errors.Is(err, merchant.ErrReferenceNotFound) || errors.Is(err, merchant.ErrBlocked) {
			return err
		}

		return fmt.Errorf("%s: get merchant reference: %w", op, err)
	}

	if merchantRef.MerchantID != input.MerchantID || merchantRef.AggregateVersion <= 0 {
		return fmt.Errorf("%s: merchant id mismatch: %w", op, merchant.ErrProtocolFailure)
	}

	var outletRefs []merchant.OutletRef
	if input.SingleOutletOnly {
		outletRef, err := uc.reference.GetOutlet(ctx, input.MerchantID, input.OutletID)
		if err != nil {
			if errors.Is(err, merchant.ErrReferenceNotFound) || errors.Is(err, merchant.ErrBlocked) {
				return err
			}

			return fmt.Errorf("%s: get outlet reference: %w", op, err)
		}

		if outletRef.OutletID != input.OutletID || outletRef.MerchantID != input.MerchantID {
			return fmt.Errorf("%s: outlet identity mismatch: %w", op, merchant.ErrProtocolFailure)
		}

		outletRefs = []merchant.OutletRef{outletRef}
	} else if input.InvalidateOutlets {
		outletRefs, err = uc.listAllOutlets(ctx, input.MerchantID)
		if err != nil {
			return fmt.Errorf("%s: list outlets: %w", op, err)
		}
	}

	if err := uc.recordReferenceKnowledge(ctx, merchantRef, outletRefs); err != nil {
		return err
	}

	now := uc.clock.Now()
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			inboxQ := uc.inbox.Tx(tx)

			inbox, acquired, err := inboxQ.AcquireForProcessing(ctx, input.Event, now)
			if err != nil {
				return err
			}

			switch acquired {
			case model.InboxAcquireAlreadyProcessed:
				return nil

			case model.InboxAcquireNew:
				// continue

			case model.InboxAcquirePayloadMismatch:
				return fmt.Errorf("%s: inbox acquire conflict: %w", op, merchant.ErrBlocked)

			default:
				return fmt.Errorf("%s: inbox acquire conflict", op)
			}

			if err := uc.applyProjections(ctx, tx, input, merchantRef, outletRefs, now); err != nil {
				return err
			}

			_, err = inboxQ.MarkProcessed(ctx, inbox.ID, now, now)
			return err
		})
	})
	if errors.Is(err, repo.ErrMerchantReferenceConflict) {
		return fmt.Errorf("%s: reference conflict: %w", op, merchant.ErrBlocked)
	}

	if err != nil {
		return fmt.Errorf("%s: persist projections: %w", op, err)
	}

	return nil
}

// applyProjections shares the transactional projection boundary between events and reconciliation.
func (uc *UseCase) applyProjections(
	ctx context.Context,
	tx repo.Tx,
	input LifecycleInput,
	merchantRef merchant.MerchantRef,
	outletRefs []merchant.OutletRef,
	now time.Time,
) error {
	const op = "merchantreferenceuc.applyProjections"
	profileQ := uc.profiles.Tx(tx)
	outletQ := uc.outlets.Tx(tx)
	commercialStatus, err := mapMerchantCommercialStatus(merchantRef.CommercialStatus)
	if err != nil {
		return err
	}

	// Lifecycle never creates BNPL accounts — only refreshes existing projections.
	// Merchant commercial status is stored separately and never rewrites
	// the BNPL-owned MerchantProfile.Status.
	var contractingSubjectID *model.ExternalSubjectID
	if !merchantRef.ContractingSubjectID.IsZero() {
		contractingSubjectID = &merchantRef.ContractingSubjectID
	}

	applied, err := profileQ.ApplyReferenceProjection(
		ctx,
		input.MerchantID,
		contractingSubjectID,
		merchantRef.TradeName,
		commercialStatus,
		merchantRef.AggregateVersion,
		now,
	)
	if err != nil {
		return fmt.Errorf("%s: apply merchant projection: %w", op, err)
	}

	profile, err := profileQ.GetByMerchantID(ctx, input.MerchantID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			// No account yet. Preserve all observed floors for future provisioning.
			if err := uc.requireCurrentReferences(ctx, tx, merchantRef, outletRefs); err != nil {
				return err
			}

			return nil
		}

		return err
	}

	if !applied && profile.AggregateVersion == merchantRef.AggregateVersion &&
		(profile.DisplayName != merchantRef.TradeName || profile.CommercialStatus != commercialStatus ||
			(contractingSubjectID != nil && (profile.ExternalSubjectID == nil || *profile.ExternalSubjectID != *contractingSubjectID))) {
		return fmt.Errorf("%s: merchant projection conflict: %w", op, merchant.ErrBlocked)
	}

	for _, outletRef := range outletRefs {
		if outletRef.MerchantID != input.MerchantID || outletRef.OutletID.IsZero() || !outletRef.ValidVersions() {
			return fmt.Errorf("%s: outlet merchant mismatch: %w", op, merchant.ErrProtocolFailure)
		}

		outletStatus, err := mapOutletStatus(outletRef.Status)
		if err != nil {
			return err
		}

		jurisdiction := profile.Jurisdiction
		if !jurisdiction.IsValid() {
			jurisdiction = model.IRJurisdiction
		}

		applied, err := outletQ.UpsertReferenceProjection(
			ctx,
			profile.ID,
			input.MerchantID,
			outletRef.OutletID,
			outletRef.DisplayName,
			outletStatus,
			outletRef.Presences,
			outletRef.OrderPreparationOnly,
			jurisdiction,
			outletRef.AggregateVersion,
			now,
		)
		if err != nil {
			return fmt.Errorf("%s: apply outlet projection: %w", op, err)
		}

		if !applied {
			stored, err := outletQ.GetByOutletID(ctx, outletRef.OutletID)
			if err != nil {
				return fmt.Errorf("%s: reload outlet projection: %w", op, err)
			}

			if stored.MerchantProfileID != profile.ID || stored.ExternalMerchantID != input.MerchantID {
				return fmt.Errorf("%s: outlet ownership conflict: %w", op, merchant.ErrBlocked)
			}

			if stored.AggregateVersion == outletRef.AggregateVersion &&
				(stored.DisplayName != outletRef.DisplayName || stored.Status != outletStatus ||
					stored.OrderPreparationOnly != outletRef.OrderPreparationOnly || !samePresences(stored.Presences, outletRef.Presences)) {
				return fmt.Errorf("%s: outlet projection conflict: %w", op, merchant.ErrBlocked)
			}
		}
	}

	if err := uc.requireCurrentReferences(ctx, tx, merchantRef, outletRefs); err != nil {
		return err
	}
	return nil
}

func (uc *UseCase) listAllOutlets(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) ([]merchant.OutletRef, error) {
	outlets, err := uc.readOutletPages(ctx, merchantID)
	if errors.Is(err, merchant.ErrInvalidPageToken) {
		// Expired cursors restart at the first page. Do not mix rows from
		// different traversals or keep restarting against a failing source.
		return uc.readOutletPages(ctx, merchantID)
	}

	return outlets, err
}

func (uc *UseCase) readOutletPages(ctx context.Context, merchantID model.ExternalMerchantID) ([]merchant.OutletRef, error) {
	const op = "merchantreferenceuc.readOutletPages"

	const pageSize = 100
	const maxPages = 1000
	tokens := map[string]struct{}{}
	var (
		token    string
		previous string
		outlets  []merchant.OutletRef
	)
	for range maxPages {
		page, err := uc.reference.ListMerchantOutlets(ctx, merchantID, pageSize, token)
		if err != nil {
			if errors.Is(err, merchant.ErrReferenceNotFound) || errors.Is(err, merchant.ErrBlocked) {
				return nil, err
			}

			return nil, fmt.Errorf("%s: %w", op, err)
		}

		if len(page.Outlets) > pageSize {
			return nil, fmt.Errorf("%s: oversized outlet page: %w", op, merchant.ErrProtocolFailure)
		}

		for _, outlet := range page.Outlets {
			if outlet.MerchantID != merchantID || outlet.OutletID.IsZero() || !outlet.ValidVersions() {
				return nil, fmt.Errorf("%s: invalid outlet in page: %w", op, merchant.ErrProtocolFailure)
			}

			current := outlet.OutletID.String()
			if current <= previous {
				return nil, fmt.Errorf("%s: duplicate or out-of-order outlet: %w", op, merchant.ErrProtocolFailure)
			}

			previous = current
			outlets = append(outlets, outlet)
		}
		if page.NextPageToken == "" {
			return outlets, nil
		}

		if len(page.Outlets) == 0 {
			return nil, fmt.Errorf("%s: cursor without outlet rows: %w", op, merchant.ErrProtocolFailure)
		}

		if _, exists := tokens[page.NextPageToken]; exists {
			return nil, fmt.Errorf("%s: repeated page token: %w", op, merchant.ErrProtocolFailure)
		}

		tokens[page.NextPageToken] = struct{}{}
		token = page.NextPageToken
	}

	return nil, fmt.Errorf("%s: page limit exceeded: %w", op, merchant.ErrProtocolFailure)
}

// requireCurrentReferences fences the final projection commit against all known
// versions. A stale or conflicting snapshot must not acknowledge the event.
func (uc *UseCase) requireCurrentReferences(
	ctx context.Context,
	tx repo.Tx,
	merchantRef merchant.MerchantRef,
	outlets []merchant.OutletRef,
) error {
	const op = "merchantreferenceuc.requireCurrentReferences"
	q := uc.versions.Tx(tx)
	floor, err := q.Observe(ctx, merchantRef.VersionObservation())
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if floor > merchantRef.AggregateVersion {
		return fmt.Errorf("%s: merchant reference behind floor: %w", op, repo.ErrStaleMerchantReference)
	}

	for _, outlet := range outlets {
		if err := outlet.Evidence().RequireCurrent(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
	}

	return nil
}

// recordReferenceKnowledge commits the newest dimension even if another
// dimension is stale. Failed projection updates cannot erase known versions.
func (uc *UseCase) recordReferenceKnowledge(
	ctx context.Context,
	merchantRef merchant.MerchantRef,
	outlets []merchant.OutletRef,
) error {
	const op = "merchantreferenceuc.recordReferenceKnowledge"
	stale := false
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.versions.Tx(tx)
			floor, err := q.Observe(ctx, merchantRef.VersionObservation())
			if err != nil {
				return err
			}
			stale = floor > merchantRef.AggregateVersion
			for _, outlet := range outlets {
				fresh, err := outlet.Evidence().ObserveVersions(ctx, q)
				if err != nil {
					return err
				}
				stale = stale || !fresh
			}
			return nil
		})
	})
	if errors.Is(err, repo.ErrMerchantReferenceConflict) {
		return fmt.Errorf("%s: %w", op, merchant.ErrBlocked)
	}

	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if stale {
		return fmt.Errorf("%s: %w", op, repo.ErrStaleMerchantReference)
	}
	return nil
}

func samePresences(a, b []model.OutletPresence) bool {
	if len(a) != len(b) {
		return false
	}

	for _, p := range a {
		if !slices.Contains(b, p) {
			return false
		}
	}

	return true
}
