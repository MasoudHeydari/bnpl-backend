package creditallocationuc

import (
	"context"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var nationalCodePattern = regexp.MustCompile(`^[0-9]{10}$`)

// EligibilityInput is an unverified Iranian national code. A nil
// GroupCode explicitly removes group membership while preserving the person
// entry and individual rules. No CustomerProfile/CreditOwner is created.
type EligibilityInput struct {
	NationalCode string  `json:"national_code"`
	GroupCode    *string `json:"group_code"`
}

// RegisterEligibilityInTx registers an identity by national code and optionally
// changes the one effective membership. The importer calls this operation
// under the exclusive configuration lock.
func RegisterEligibilityInTx(ctx context.Context, q repo.CreditAllocationTxQueryer, input EligibilityInput, actor string, now time.Time) (model.CreditEligibilityEntry, error) {
	if !nationalCodePattern.MatchString(input.NationalCode) {
		return model.CreditEligibilityEntry{}, invalidInput("national_code")
	}
	if !validActor(actor) {
		return model.CreditEligibilityEntry{}, invalidInput("actor")
	}
	if input.GroupCode != nil {
		if !groupCodePattern.MatchString(*input.GroupCode) {
			return model.CreditEligibilityEntry{}, invalidInput("group_code")
		}
		if _, err := q.GetGroup(ctx, *input.GroupCode); err != nil {
			return model.CreditEligibilityEntry{}, err
		}
	}
	entry, err := q.GetEligibilityByNationalCode(ctx, input.NationalCode)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		entry, err = q.InsertEligibility(ctx, model.CreditEligibilityEntry{NationalCode: input.NationalCode, CreatedBy: actor, CreatedAt: now})
	}
	if err != nil {
		return model.CreditEligibilityEntry{}, err
	}
	membership, err := q.GetMembership(ctx, entry.ID)
	if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.CreditEligibilityEntry{}, err
	}
	if err == nil && sameGroup(membership.GroupCode, input.GroupCode) {
		return entry, err
	}
	version := int64(1)
	if err == nil {
		version = membership.Version + 1
	}
	if _, err = q.PutMembership(ctx, model.CreditGroupMembership{EligibilityID: entry.ID, Version: version, GroupCode: input.GroupCode, CreatedBy: actor, CreatedAt: now}); err != nil {
		return model.CreditEligibilityEntry{}, err
	}
	if err = q.QueueEligibility(ctx, &entry.ID, nil, nil, nil, now); err != nil {
		return model.CreditEligibilityEntry{}, err
	}
	return entry, nil
}

func sameGroup(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func (uc *UseCase) importEligibility(
	ctx context.Context,
	commandID uuid.UUID,
	operation string,
	rows []EligibilityInput,
	actor string,
) ([]model.CreditEligibilityEntry, error) {
	if !validActor(actor) {
		return nil, invalidInput("actor")
	}

	intent := struct {
		Actor string
		Rows  []EligibilityInput
	}{actor, rows}

	return runConfigurationCommand(
		ctx,
		uc,
		commandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx, q repo.CreditAllocationTxQueryer) ([]model.CreditEligibilityEntry, error) {
			if err := prevalidateImportBatch(rows, uc.importMaxItems); err != nil {
				return nil, err
			}

			now := uc.clock.Now().UTC()
			out := make([]model.CreditEligibilityEntry, 0, len(rows))
			for _, row := range rows {
				entry, err := RegisterEligibilityInTx(
					ctx,
					q,
					row,
					actor,
					now,
				)
				if err != nil {
					return nil, err
				}

				out = append(out, entry)
				if err := uc.auditChange(
					ctx,
					tx,
					actor,
					"credit_eligibility.put",
					"credit_eligibility",
					entry.ID.String(),
					map[string]any{"group_code": row.GroupCode},
					now,
				); err != nil {
					return nil, err
				}
			}

			return out, nil
		},
	)
}

func prevalidateImportBatch(rows []EligibilityInput, importMaxItems int) error {
	if len(rows) == 0 || len(rows) > importMaxItems {
		return invalidInput("rows")
	}

	groups := make(map[string]*string, len(rows))
	for _, row := range rows {
		if !nationalCodePattern.MatchString(row.NationalCode) {
			return invalidInput("national_code")
		}

		if g, ok := groups[row.NationalCode]; ok && !sameGroup(g, row.GroupCode) {
			return invalidInput("group_code")
		}

		groups[row.NationalCode] = row.GroupCode

	}

	return nil
}
