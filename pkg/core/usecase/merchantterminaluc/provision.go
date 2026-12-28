package merchantterminaluc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantterminal"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// errTerminalSetupAdmissionRequired is returned when a new terminal would be
// created but Merchant Reference commercial facts were not confirmed for
// this attempt. The transaction rolls back; Provision admits outside Tx and
// retries once. Exact issuance replay never requires current admission.
var errTerminalSetupAdmissionRequired = errors.New(
	"terminal provisioning requires merchant reference admission",
)

// Provision creates the merchant's terminal: it generates the public
// terminal_id, stores the v1 credential, persists initial server-side
// permission assignments, and issues the first plaintext API key.
// The merchant account must be active; each outlet may own only one terminal.
//
// Provision is idempotent per outlet and IdempotencyKey: a retry within
// Config.IssuanceDeliveryTTL returns the same terminal and API key while that
// credential is still ACTIVE. Reusing the key after the replay window, after the
// credential was superseded by a rotation, or after the secret was purged is an
// idempotency conflict, and a key bound to a different request fingerprint is
// always a conflict. Each attempt runs in its own transaction because a unique
// violation aborts the PostgreSQL transaction that hit it, so a terminal id
// collision cannot be retried inside the same one.
//
// Admission boundary: only new issuance requires an approved BNPL purchase
// channel and current Merchant Reference evidence for that exact channel.
// Existing terminals never require a new eligibility read or an external call.
//
// The write transaction locks the profile before the outlet and classifies
// replay or new provisioning. When that transaction finds no terminal and admission has
// not been performed for this call, it rolls back with
// errTerminalSetupAdmissionRequired before any write; Provision then admits outside
// the transaction (never a network call inside a Tx) and retries. Because the
// classification is re-made under lock on every attempt, a concurrent state
// change cannot turn a replay into a new terminal without admission, and
// admission happens at most once per call. Cross-service TOCTOU remains: Merchant
// may revoke between admission and local commit.
func (uc *UseCase) Provision(ctx context.Context, input ProvisionInput) (ProvisionOutput, error) {
	const op = "merchantterminaluc.UseCase.Provision"

	if input.ExternalMerchantID.IsZero() {
		return ProvisionOutput{}, merchantIDRequiredError()
	}

	if input.ExternalOutletID.IsZero() {
		return ProvisionOutput{}, outletIDRequiredError()
	}

	err := model.ValidateMerchantTerminalChannel(input.Channel)
	if err != nil {
		return ProvisionOutput{}, terminalChannelInvalidError()
	}

	err = validateIdempotencyKey(input.IdempotencyKey)
	if err != nil {
		return ProvisionOutput{}, err
	}

	var (
		lastRetryable error
		admitted      extmerchant.AdmissionEvidence
	)

	// Only retryable storage races consume the attempt budget. The single
	// admission round trip is bounded by the evidence for this outlet.
	for attempt := 0; attempt < provisionMaxAttempts; {
		output, attemptErr := uc.provisionOnce(ctx, input, admitted)
		if attemptErr == nil {
			return output, nil
		}

		if errors.Is(attemptErr, errTerminalSetupAdmissionRequired) {
			if admitted.Covers(input.ExternalMerchantID, input.ExternalOutletID) {
				return ProvisionOutput{}, cerr.InternalError(
					fmt.Errorf("%s: admission required after admission: %w", op, attemptErr),
				)
			}

			evidence, admitErr := uc.admitTerminalSetup(ctx, input)
			if admitErr != nil {
				return ProvisionOutput{}, admitErr
			}

			admitted = evidence

			continue
		}

		if !isRetryableProvisionError(attemptErr) {
			return ProvisionOutput{}, attemptErr
		}

		lastRetryable = attemptErr
		attempt++
	}

	return ProvisionOutput{}, provisionContendedError(
		fmt.Errorf("%s: gave up after %d attempts: %w", op, provisionMaxAttempts, lastRetryable),
	)
}

// admitTerminalSetup reads current Merchant Reference commercial facts.
// It performs a network call and must run outside any transaction.
func (uc *UseCase) admitTerminalSetup(ctx context.Context, input ProvisionInput) (extmerchant.AdmissionEvidence, error) {
	const op = "merchantterminaluc.UseCase.admitTerminalSetup"

	evidence, err := extmerchant.AdmitTerminalSetup(
		ctx,
		uc.reference,
		input.ExternalMerchantID,
		input.ExternalOutletID,
		input.Channel,
	)
	if err != nil {
		if errors.Is(err, extmerchant.ErrTerminalSetupNotAllowed) {
			return extmerchant.AdmissionEvidence{}, terminalSetupNotAllowedError(fmt.Errorf("%s: %w", op, err))
		}

		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: %w", op, err))
	}

	return evidence, nil
}

func isRetryableProvisionError(err error) bool {
	return errors.Is(err, repo.ErrMerchantTerminalIDTaken) ||
		errors.Is(err, repo.ErrMerchantTerminalExists)
}

func (uc *UseCase) provisionOnce(
	ctx context.Context,
	input ProvisionInput,
	terminalAdmission extmerchant.AdmissionEvidence,
) (ProvisionOutput, error) {
	const op = "merchantterminaluc.UseCase.provisionOnce"

	var output ProvisionOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					profileQ := uc.merchantProfile.Tx(tx)
					outletQ := uc.merchantOutlet.Tx(tx)

					// Acquire the same profile fence used by channel eligibility
					// changes before locking the outlet or terminal.
					profile, err := profileQ.LockByMerchantID(ctx, input.ExternalMerchantID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return merchantProfileNotFoundError(err)
						}

						return fmt.Errorf("%s: load merchant profile: %w", op, err)
					}

					if !profile.Status.IsActive() {
						return merchantNotActiveError(
							fmt.Errorf("%s: merchant status is %q", op, profile.Status),
						)
					}

					outlet, err := outletQ.LockByOutletID(ctx, input.ExternalOutletID)
					if err != nil {
						if cerr.IsCode(err, cerr.CodeResourceNotFound) {
							return outletNotFoundError(err)
						}

						return fmt.Errorf("%s: lock outlet: %w", op, err)
					}

					if outlet.ExternalMerchantID != input.ExternalMerchantID ||
						outlet.MerchantProfileID != profile.ID {
						return outletOwnershipError(
							fmt.Errorf("%s: outlet does not belong to merchant", op),
						)
					}

					terminalQ := uc.merchantTerminal.Tx(tx)
					now := uc.clock.Now().UTC()
					storedKey := provisionKeyPrefix + input.IdempotencyKey
					fingerprint := provisionFingerprint(
						input.ExternalMerchantID,
						input.ExternalOutletID,
						input.Channel,
					)

					existing, err := terminalQ.LockByOutletID(ctx, outlet.ID)
					switch {
					case err == nil:
						// Exact issuance replay never requires current admission.
						replayed, replayErr := uc.replayProvision(
							ctx,
							terminalQ,
							existing,
							storedKey,
							fingerprint,
							now,
						)
						if replayErr != nil {
							return replayErr
						}

						output = replayed

						return nil

					case cerr.IsCode(err, cerr.CodeResourceNotFound):
						if !outlet.Status.IsActive() {
							return terminalSetupNotAllowedError(fmt.Errorf("%s: outlet is not active", op))
						}

						channelsQ := uc.channels.Tx(tx)
						err = requireApprovedTerminalChannel(ctx, channelsQ, profile.ID, input.Channel)
						if err != nil {
							return err
						}

						if !terminalAdmission.Covers(input.ExternalMerchantID, input.ExternalOutletID) {
							return errTerminalSetupAdmissionRequired
						}

						versionsQ := uc.versions.Tx(tx)
						if err := terminalAdmission.RequireCurrent(ctx, versionsQ); err != nil {
							return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: verify terminal admission: %w", op, err))
						}

						created, createErr := uc.createTerminal(
							ctx,
							terminalQ,
							outlet.ID,
							input.ExternalMerchantID,
							input.Channel,
							storedKey,
							fingerprint,
							now,
						)
						if createErr != nil {
							return createErr
						}

						output = created

						return nil

					default:
						return fmt.Errorf("%s: lock merchant terminal: %w", op, err)
					}
				},
			)
		},
	)
	if err != nil {
		return ProvisionOutput{}, err
	}

	return output, nil
}

// requireApprovedTerminalChannel reads exact-channel eligibility while the
// caller holds the merchant profile lock used by eligibility mutations.
func requireApprovedTerminalChannel(
	ctx context.Context,
	channelsQ repo.MerchantPurchaseChannelEligibilityQueryer,
	profileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) error {
	const op = "merchantterminaluc.requireApprovedTerminalChannel"

	eligibility, err := channelsQ.GetByMerchantAndChannel(ctx, profileID, channel)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return terminalSetupNotAllowedError(fmt.Errorf("%s: %w", op, err))
		}

		return fmt.Errorf("%s: load purchase channel eligibility: %w", op, err)
	}

	if eligibility.MerchantProfileID != profileID ||
		eligibility.Channel != channel || !eligibility.IsApproved() {
		return terminalSetupNotAllowedError(fmt.Errorf("%s: terminal channel eligibility is not approved", op))
	}

	return nil
}

// replayProvision answers a retry for a merchant that already owns a terminal.
// Only the request that created the terminal can replay; any other key means
// the merchant is already provisioned, and a key bound to a different request
// fingerprint is an idempotency conflict.
func (uc *UseCase) replayProvision(
	ctx context.Context,
	terminalQ repo.MerchantTerminalTxQueryer,
	terminal model.MerchantTerminal,
	storedKey string,
	fingerprint string,
	now time.Time,
) (ProvisionOutput, error) {
	const op = "merchantterminaluc.UseCase.replayProvision"

	if !terminal.Status.IsActive() {
		return ProvisionOutput{}, terminalNotActiveError(
			fmt.Errorf("%s: terminal status is %q", op, terminal.Status),
		)
	}

	delivery, err := terminalQ.GetIssuanceDeliveryByIdempotencyKey(ctx, terminal.ID, storedKey)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return ProvisionOutput{}, terminalAlreadyProvisionedError(
				fmt.Errorf("%s: no delivery for idempotency key", op),
			)
		}

		return ProvisionOutput{}, fmt.Errorf("%s: load issuance delivery: %w", op, err)
	}

	if delivery.RequestFingerprint != fingerprint {
		return ProvisionOutput{}, idempotencyConflictError(
			fmt.Errorf("%s: idempotency key was used for a different request", op),
		)
	}

	replayed, err := uc.replayIssuance(ctx, terminalQ, delivery, now)
	if err != nil {
		return ProvisionOutput{}, err
	}

	return ProvisionOutput{
		ExternalMerchantID: terminal.ExternalMerchantID,
		TerminalID:         terminal.TerminalID,
		CredentialID:       replayed.credential.ID,
		CredentialVersion:  replayed.credential.Version,
		APIKey:             replayed.plaintext,
		CreatedAt:          replayed.credential.CreatedAt,
		ExpiresAt:          replayed.expiresAt,
		Replayed:           true,
	}, nil
}

// createTerminal stores a new terminal with its first credential and the
// encrypted issuance delivery.
func (uc *UseCase) createTerminal(
	ctx context.Context,
	terminalQ repo.MerchantTerminalTxQueryer,
	outletID model.MerchantOutletID,
	merchantID model.ExternalMerchantID,
	channel model.PurchaseChannel,
	storedKey string,
	fingerprint string,
	now time.Time,
) (ProvisionOutput, error) {
	const op = "merchantterminaluc.UseCase.createTerminal"

	err := model.ValidateMerchantTerminalChannel(channel)
	if err != nil {
		return ProvisionOutput{}, terminalChannelInvalidError()
	}

	terminalID, err := model.GenerateTerminalID(uc.random)
	if err != nil {
		return ProvisionOutput{}, cerr.InternalError(fmt.Errorf("%s: generate terminal id: %w", op, err))
	}

	key, err := uc.newIssuedKey()
	if err != nil {
		return ProvisionOutput{}, err
	}

	terminal, err := terminalQ.CreateTerminal(
		ctx,
		outletID,
		merchantID,
		terminalID,
		channel,
		model.ActiveMerchantTerminalStatus,
		now,
		now,
	)
	if err != nil {
		return ProvisionOutput{}, fmt.Errorf("%s: create terminal: %w", op, err)
	}

	credential, err := terminalQ.CreateCredential(
		ctx,
		terminal.ID,
		1,
		key.hash,
		model.ActiveMerchantTerminalCredentialStatus,
		now,
		now,
		now,
	)
	if err != nil {
		return ProvisionOutput{}, fmt.Errorf("%s: create credential: %w", op, err)
	}

	err = terminalQ.ReplacePermissions(
		ctx,
		terminal.ID,
		merchantterminal.InitialPartnerTerminalPermissions(),
		now,
	)
	if err != nil {
		return ProvisionOutput{}, fmt.Errorf("%s: assign terminal permissions: %w", op, err)
	}

	expiresAt := uc.clock.Add(now, uc.cfg.IssuanceDeliveryTTL)

	delivery, err := terminalQ.CreateIssuanceDelivery(
		ctx,
		terminal.ID,
		credential.ID,
		storedKey,
		fingerprint,
		key.ciphertext,
		key.encryptionID,
		expiresAt,
		now,
	)
	if err != nil {
		return ProvisionOutput{}, fmt.Errorf("%s: create issuance delivery: %w", op, err)
	}

	_, err = terminalQ.ConsumeIssuanceDelivery(ctx, delivery.ID, now)
	if err != nil {
		return ProvisionOutput{}, fmt.Errorf("%s: consume issuance delivery: %w", op, err)
	}

	return ProvisionOutput{
		ExternalMerchantID: terminal.ExternalMerchantID,
		TerminalID:         terminal.TerminalID,
		CredentialID:       credential.ID,
		CredentialVersion:  credential.Version,
		APIKey:             key.plaintext,
		CreatedAt:          credential.CreatedAt,
		ExpiresAt:          expiresAt,
		Replayed:           false,
	}, nil
}

// ProvisionInput identifies the outlet to provision a terminal for.
type ProvisionInput struct {
	// ExternalMerchantID is the merchant that owns the outlet.
	ExternalMerchantID model.ExternalMerchantID

	// ExternalOutletID is the outlet that will own the terminal.
	ExternalOutletID model.ExternalOutletID

	// Channel is the trusted sales channel this terminal will mint for Partner
	// Create (online or pos only; payment_link is never a terminal channel).
	Channel model.PurchaseChannel

	// IdempotencyKey makes retries return the same terminal and API key.
	IdempotencyKey string
}

// ProvisionOutput carries the new terminal and its plaintext API key.
type ProvisionOutput struct {
	// ExternalMerchantID is the owning merchant.
	ExternalMerchantID model.ExternalMerchantID

	// TerminalID is the public terminal identifier.
	TerminalID model.TerminalID

	// CredentialID identifies the issued credential.
	CredentialID model.MerchantTerminalCredentialID

	// CredentialVersion is the version of the issued credential.
	CredentialVersion int64

	// APIKey is the plaintext API key, shown once at issuance (and idempotent
	// replay inside the delivery TTL). Callers must store it; Get never returns it.
	APIKey string

	// CreatedAt is when the terminal's first credential was created.
	CreatedAt time.Time

	// ExpiresAt is when the key can no longer be replayed to an idempotent retry.
	ExpiresAt time.Time

	// Replayed reports that the key came from an earlier identical request.
	Replayed bool
}
