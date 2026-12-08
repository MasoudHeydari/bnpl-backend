package businesspartnermembershipuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type membershipCommand struct {
	ID          uuid.UUID
	Actor       uuid.UUID
	Partner     model.BusinessPartnerID
	Target      uuid.UUID
	Eligibility model.DecisionID
}

func onMembership(in MembershipInput) membershipCommand {
	return membershipCommand{ID: in.CommandID, Actor: in.ActorID, Partner: in.BusinessPartnerID, Target: in.MembershipID.UUID()}
}

type receiptResult struct {
	Result          Output
	OpenObligations *model.CreditOwnerObligations
}

type decisionIdentity struct{ key, fingerprint string }

func (uc *UseCase) runCommand(
	ctx context.Context,
	name string,
	c membershipCommand,
	verifyExternal bool,
	mutate func(context.Context, repo.Tx, decisionIdentity) (receiptResult, error),
) (Output, error) {
	const op = "businesspartnermembershipuc.UseCase.runCommand"

	if c.ID == uuid.Nil || c.Actor == uuid.Nil || c.Partner.IsZero() || c.Target == uuid.Nil {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("command_id, authenticated actor, business partner and command target are required"))
	}

	operation := "membership." + name
	hash, err := commandreceipt.Fingerprint(c)
	if err != nil {
		return Output{}, err
	}

	identity := decisionIdentity{key: operation + ":" + c.ID.String(), fingerprint: "sha256:" + hash}
	decode := func(saved repo.CommandReceipt) (receiptResult, error) {
		if saved.Operation != operation || saved.Fingerprint != hash {
			return receiptResult{}, idempotencyConflict(fmt.Errorf("command_id already used for a different membership operation"))
		}

		return commandreceipt.Decode[receiptResult](saved, operation, hash)
	}
	respond := func(result receiptResult, replay bool) (Output, error) {
		result.Result.Replayed = replay
		if result.OpenObligations != nil {
			return result.Result, openObligationsError(operation, *result.OpenObligations)
		}

		return result.Result, nil
	}

	// Only network-dependent operations need a non-locking preflight. Thus an
	// authorized committed replay works while Identity is unavailable or the
	// partner has subsequently been suspended.
	readCommitted := func() (saved repo.CommandReceipt, err error) {
		err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			saved, err = uc.receipts.Read(ctx, conn, c.ID)
			return err
		})
		return
	}
	if verifyExternal {
		saved, readErr := readCommitted()
		if readErr == nil {
			result, err := decode(saved)
			if err != nil {
				return Output{}, err
			}

			return respond(result, true)
		}

		if !cerr.IsCode(readErr, cerr.CodeResourceNotFound) {
			return Output{}, readErr
		}

		if _, err := uc.partnerValidator.ValidatePartnerForCredit(ctx, c.Partner); err != nil {
			// A concurrent retry may have committed between preflight and the
			// external check. Reuse its exact receipt if present.
			if saved, readErr := readCommitted(); readErr == nil {
				result, err := decode(saved)
				if err != nil {
					return Output{}, err
				}

				return respond(result, true)
			}

			return Output{}, fmt.Errorf("%s: verify business partner outside transaction: %w", op, err)
		}
	}

	var result receiptResult
	var replay bool
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if err := uc.receipts.Lock(ctx, tx, c.ID); err != nil {
				return err
			}

			saved, err := uc.receipts.Get(ctx, tx, c.ID)
			if err == nil {
				replay = true
				result, err = decode(saved)
				return err
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return err
			}

			result, err = mutate(ctx, tx, identity)
			if err != nil {
				return err
			}

			canonicalReceiptTimes(&result.Result)
			return commandreceipt.Save(
				ctx,
				uc.receipts,
				tx,
				c.ID,
				operation,
				hash,
				result,
			)
		})
	})
	if err != nil {
		return Output{}, err
	}

	return respond(result, replay)
}

// Canonical time location keeps the first HTTP response and byte-for-byte time
// fields on receipt replay independent of PostgreSQL session/worker timezone.
func canonicalReceiptTimes(out *Output) {
	m := &out.Membership
	m.CreatedAt, m.UpdatedAt = m.CreatedAt.UTC(), m.UpdatedAt.UTC()
	m.SuspendedAt, m.TerminationRequestedAt, m.TerminatedAt = receiptUTC(m.SuspendedAt), receiptUTC(m.TerminationRequestedAt), receiptUTC(m.TerminatedAt)
	if out.Decision != nil {
		d := out.Decision
		d.CreatedAt, d.DecidedAt = d.CreatedAt.UTC(), d.DecidedAt.UTC()
		d.ExpiresAt, d.ReviewableUntil = receiptUTC(d.ExpiresAt), receiptUTC(d.ReviewableUntil)
	}
}

func receiptUTC(pointer *time.Time) *time.Time {
	if pointer == nil {
		return nil
	}

	t := pointer.UTC()
	return &t
}
