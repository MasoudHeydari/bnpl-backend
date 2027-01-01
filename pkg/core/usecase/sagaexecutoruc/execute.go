package sagaexecutoruc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
)

func (uc *UseCase) executeClaimed(ctx context.Context, instance model.SagaInstance) error {
	const op = "sagaexecutoruc.UseCase.executeClaimed"

	definition, ok := uc.definitions.Definition(instance.Type, instance.DefinitionVersion)
	if !ok {
		return fmt.Errorf(
			"%s: %w: type %q version %d",
			op,
			saga.ErrDefinitionNotFound,
			instance.Type,
			instance.DefinitionVersion,
		)
	}

	if err := saga.ValidateDefinition(definition); err != nil {
		return err
	}

	if instance.Phase == model.CompensatingSagaPhase {
		return uc.executeCompensation(ctx, definition, instance)
	}

	return uc.executeForward(ctx, definition, instance)
}
