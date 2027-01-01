package creditallocationuc

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PutGroup creates or replaces group metadata. Repeating the same desired
// state is a no-op. Only pending requests are queued on enablement.
func (uc *UseCase) PutGroup(ctx context.Context, commandID uuid.UUID, code, name string, enabled bool, actor string) (model.CreditGroup, error) {
	name = strings.TrimSpace(name)
	if !groupCodePattern.MatchString(code) {
		return model.CreditGroup{}, invalidInput("code")
	}
	if len(name) == 0 || len([]rune(name)) > 128 {
		return model.CreditGroup{}, invalidInput("name")
	}
	if !validActor(actor) {
		return model.CreditGroup{}, invalidInput("actor")
	}

	intent := struct {
		Code, Name, Actor string
		Enabled           bool
	}{code, name, actor, enabled}
	return runConfigurationCommand(
		ctx,
		uc,
		commandID,
		"credit.group.put",
		intent,
		func(ctx context.Context, tx repo.Tx, q repo.CreditAllocationTxQueryer) (model.CreditGroup, error) {
			existing, err := q.GetGroup(ctx, code)
			if err == nil && existing.Name == name && existing.Enabled == enabled {
				return existing, nil
			}

			if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return model.CreditGroup{}, err
			}

			now := uc.clock.Now().UTC()
			out, err := q.PutGroup(ctx, model.CreditGroup{Code: code, Name: name, Enabled: enabled, UpdatedBy: actor, UpdatedAt: now})
			if err != nil {
				return model.CreditGroup{}, err
			}

			if enabled {
				if err := q.QueueEligibility(
					ctx,
					nil,
					&code,
					nil,
					nil,
					now,
				); err != nil {
					return model.CreditGroup{}, err
				}
			}

			err = uc.auditChange(
				ctx,
				tx,
				actor,
				"credit_group.put",
				"credit_group",
				code,
				map[string]any{"enabled": enabled, "name": name},
				now,
			)
			return out, err
		},
	)

}
