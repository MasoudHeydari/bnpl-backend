package merchantterminaluc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Retire ends the grace period of a retiring credential of the merchant's
// terminal at once.
//
// Only a retiring credential can be retired. Retiring an already retired
// credential succeeds without change. An active or revoked credential is
// rejected; the active credential is replaced through Rotate. A credential of
// another terminal is reported as not found.
//
// Retire is a merchant operation authenticated through the gateway AuthContext
// (not partner terminal API-key authentication).
func (uc *UseCase) Retire(ctx context.Context, input RetireInput) (RetireOutput, error) {
	const op = "merchantterminaluc.UseCase.Retire"

	if input.ExternalMerchantID.IsZero() {
		return RetireOutput{}, merchantIDRequiredError()
	}

	if input.ExternalOutletID.IsZero() {
		return RetireOutput{}, outletIDRequiredError()
	}

	if input.CredentialID.IsZero() {
		return RetireOutput{}, credentialIDRequiredError()
	}

	var output RetireOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					outletQ := uc.merchantOutlet.Tx(tx)
					terminalQ := uc.merchantTerminal.Tx(tx)

					outlet, err := outletQ.LockByOutletID(ctx, input.ExternalOutletID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return outletNotFoundError(err)
						}

						return fmt.Errorf("%s: lock outlet: %w", op, err)
					}

					if outlet.ExternalMerchantID != input.ExternalMerchantID {
						return outletOwnershipError(
							fmt.Errorf("%s: outlet does not belong to merchant", op),
						)
					}

					terminal, err := terminalQ.LockByOutletID(ctx, outlet.ID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return terminalNotFoundError(err)
						}

						return fmt.Errorf("%s: lock merchant terminal: %w", op, err)
					}

					credential, err := terminalQ.GetCredentialByID(ctx, input.CredentialID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return credentialNotFoundError(err)
						}

						return fmt.Errorf("%s: load credential: %w", op, err)
					}

					if credential.MerchantTerminalID != terminal.ID {
						return credentialNotFoundError(
							fmt.Errorf("%s: credential belongs to another terminal", op),
						)
					}

					switch credential.Status {
					case model.RetiredMerchantTerminalCredentialStatus:
						output = retireOutput(credential)

						return nil

					case model.RetiringMerchantTerminalCredentialStatus:
						now := uc.clock.Now().UTC()

						retired, retireErr := terminalQ.MarkRetired(ctx, credential.ID, now, now)
						if retireErr != nil {
							return fmt.Errorf("%s: mark credential retired: %w", op, retireErr)
						}

						output = retireOutput(retired)

						return nil

					default:
						return credentialNotRetirableError(
							fmt.Errorf("%s: credential status is %q", op, credential.Status),
						)
					}
				},
			)
		},
	)
	if err != nil {
		return RetireOutput{}, err
	}

	return output, nil
}

func retireOutput(credential model.MerchantTerminalCredential) RetireOutput {
	output := RetireOutput{
		CredentialID: credential.ID,
		Version:      credential.Version,
	}

	if credential.RetiredAt != nil {
		output.RetiredAt = *credential.RetiredAt
	}

	return output
}

// RetireInput identifies a retiring credential to retire immediately.
type RetireInput struct {
	// ExternalMerchantID is the merchant taken from the gateway auth subject.
	ExternalMerchantID model.ExternalMerchantID

	// ExternalOutletID is the outlet that owns the terminal.
	ExternalOutletID model.ExternalOutletID

	// CredentialID is the credential to retire.
	CredentialID model.MerchantTerminalCredentialID
}

// RetireOutput reports the retired credential.
type RetireOutput struct {
	// CredentialID identifies the retired credential.
	CredentialID model.MerchantTerminalCredentialID

	// Version is the retired credential version.
	Version int64

	// RetiredAt is when the credential was retired.
	RetiredAt time.Time
}
