package contractuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

type merchantEntitlementRecord struct {
	MerchantEntitlementID model.ExternalMerchantEntitlementID
	ReceivableID          string
	AlreadyBound          bool
	Point                 bool
	RecognizedAt          time.Time

	// Quote is the commission assessed before the Financial Core call. It is
	// persisted with the settlement plan in the transaction that binds the
	// entitlement.
	Quote merchantsettlementuc.ActivationQuote
}

// EnsureMerchantEntitlement records the economic recognition for an activated
// checkout in Financial Core and durably binds the returned entitlement ids.
//
// The Financial Core call is deliberately outside a database transaction. This
// method performs one synchronous external call per invocation and contains no
// retry loop. If the caller invokes the operation again, the stable contract
// source reference lets Financial Core return its idempotent result safely.
func (uc *UseCase) EnsureMerchantEntitlement(
	ctx context.Context,
	contractID model.ContractID,
) error {
	recorded, err := uc.recordMerchantEntitlement(
		ctx,
		contractID,
		model.ActiveContractStatus,
	)
	if err != nil {
		return err
	}

	if recorded.AlreadyBound {
		return nil
	}

	now := uc.clock.Now().UTC()
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			if recorded.Point {
				contractRow, bindErr := contractQ.LockByID(ctx, contractID)
				if bindErr != nil {
					return bindErr
				}

				bindErr = uc.requirePointEntitlementConflictFreeTx(ctx, tx, contractRow)
				if bindErr != nil {
					return bindErr
				}
			}

			if _, bindErr := contractQ.BindMerchantEntitlementIfAbsent(
				ctx,
				contractID,
				recorded.MerchantEntitlementID,
				now,
			); bindErr != nil {
				return bindErr
			}

			bound, bindErr := contractQ.BindReceivableIfAbsent(
				ctx,
				contractID,
				recorded.ReceivableID,
				now,
			)
			if bindErr != nil {
				return bindErr
			}

			var activatedAt time.Time
			if bound.ActivatedAt != nil {
				activatedAt = *bound.ActivatedAt
			}

			return uc.merchantSettlement.RecordActivationTx(ctx, tx, recorded.Quote, activatedAt)
		})
	})
}

// recordMerchantEntitlement performs the single synchronous Financial Core
// recognition call used by both post-payment activation and merchant-funding
// activation. It never opens a transaction around the network call and never
// retries it.
func (uc *UseCase) recordMerchantEntitlement(
	ctx context.Context,
	contractID model.ContractID,
	allowedStatuses ...model.ContractStatus,
) (merchantEntitlementRecord, error) {
	const op = "contractuc.UseCase.recordMerchantEntitlement"

	var (
		contractRow model.Contract
		customer    model.CustomerProfile
		merchant    model.MerchantProfile
		first       model.Installment
		selected    checkout.Policy
		destination *model.SettlementDestinationReference
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		contractQ := uc.contract.Conn(conn)
		contractRow, err = contractQ.GetByID(ctx, contractID)
		if err != nil {
			return err
		}

		// A Point replay can have observed payment_pending just before the
		// concurrent confirmer committed the original recognition. Only an
		// already-bound active contract can take that replay path; never
		// dispatch an additional entitlement request here.
		pointActivationWon := contractRow.PointCheckoutSessionID != nil &&
			contractRow.Status == model.ActiveContractStatus &&
			contractStatusAllowed(model.PaymentPendingContractStatus, allowedStatuses) &&
			contractHasFinancialRecognition(contractRow)

		if !pointActivationWon && !contractStatusAllowed(contractRow.Status, allowedStatuses) {
			return cerr.Conflict(
				fmt.Errorf("%s: contract status does not allow merchant entitlement recording", op),
				map[string]any{"contract_id": contractID, "status": contractRow.Status},
			)
		}

		if contractHasFinancialRecognition(contractRow) {
			return nil
		}

		if contractRow.PointCheckoutSessionID != nil {
			destination, err = uc.pointEntitlementDestination(ctx, conn, contractRow)
			if err != nil {
				return err
			}
		}

		decisionQ := uc.decision.Conn(conn)
		decision, err := decisionQ.GetByID(ctx, contractRow.DecisionID)
		if err != nil {
			return err
		}

		selected, err = uc.managedRuntime.HistoricalCheckoutForDecision(ctx, conn, uc.checkoutPolicies, decision)
		if err != nil {
			return fmt.Errorf("%s: resolve persisted checkout policy: %w", op, err)
		}

		customerProfileQ := uc.customerProfile.Conn(conn)
		customer, err = customerProfileQ.GetByID(ctx, contractRow.CustomerID)
		if err != nil {
			return err
		}

		merchantProfileQ := uc.merchantProfile.Conn(conn)
		merchant, err = merchantProfileQ.GetByID(ctx, contractRow.MerchantProfileID)
		if err != nil {
			return err
		}

		installmentQ := uc.installment.Conn(conn)
		installments, err := installmentQ.ListByContractID(ctx, contractID)
		if err != nil {
			return err
		}

		var ok bool
		first, ok = firstInstallment(installments)
		if !ok {
			return cerr.InternalError(fmt.Errorf("%s: contract first installment is missing", op))
		}

		return nil
	})
	if err != nil {
		return merchantEntitlementRecord{}, err
	}

	if contractHasFinancialRecognition(contractRow) {
		if contractRow.PointCheckoutSessionID != nil {
			if uc.financialExecutions == nil {
				return merchantEntitlementRecord{}, cerr.ServiceUnavailable(fmt.Errorf("%s: durable point entitlement execution is not configured", op))
			}

			err = commandreceipt.RequireNoFinancialConflict(
				ctx,
				uc.pool,
				uc.financialExecutions,
				merchantEntitlementCommandID(contractRow.ID),
				merchantEntitlementOperation,
			)
			if err != nil {
				return merchantEntitlementRecord{}, err
			}
		}

		return merchantEntitlementRecord{
			MerchantEntitlementID: *contractRow.FinancialMerchantEntitlementID,
			ReceivableID:          strings.TrimSpace(*contractRow.FinancialReceivableID),
			AlreadyBound:          true,
		}, nil
	}

	plan, err := buildContractPlan(selected, model.CheckoutDecisionAllocation{
		RequestedAmountMinor:        contractRow.RequestedAmountMinor,
		ApprovedFinancedAmountMinor: contractRow.ApprovedFinancedAmountMinor,
		UpfrontAmountMinor:          contractRow.UpfrontAmountMinor,
	}, first)
	if err != nil {
		return merchantEntitlementRecord{}, cerr.InternalError(fmt.Errorf("%s: rebuild contract plan: %w", op, err))
	}

	collectedCash := plan.CollectedCashAmountMinor
	receivable := plan.ReceivableAmountMinor
	if receivable != contractRow.RemainingPrincipalAmountMinor {
		return merchantEntitlementRecord{}, cerr.InternalError(
			fmt.Errorf("%s: policy receivable does not match contract remaining principal", op),
		)
	}

	merchantPayable, err := model.AddAmountMinor(collectedCash, receivable)
	if err != nil {
		return merchantEntitlementRecord{}, cerr.InternalError(fmt.Errorf("%s: merchant payable: %w", op, err))
	}

	if merchantPayable != contractRow.RequestedAmountMinor {
		return merchantEntitlementRecord{}, cerr.InternalError(
			fmt.Errorf("%s: merchant payable does not match checkout amount", op),
		)
	}

	collectedCashPaymentIntentID := ""
	if collectedCash > 0 {
		if contractRow.FinancialPaymentIntentID == nil || strings.TrimSpace(*contractRow.FinancialPaymentIntentID) == "" {
			return merchantEntitlementRecord{}, cerr.InternalError(
				fmt.Errorf("%s: successful checkout payment intent id is missing", op),
			)
		}

		collectedCashPaymentIntentID = strings.TrimSpace(*contractRow.FinancialPaymentIntentID)
	}

	cashMinor, err := model.AmountMinorInt64(collectedCash)
	if err != nil {
		return merchantEntitlementRecord{}, cerr.InternalError(fmt.Errorf("%s: collected cash amount: %w", op, err))
	}

	receivableMinor, err := model.AmountMinorInt64(receivable)
	if err != nil {
		return merchantEntitlementRecord{}, cerr.InternalError(fmt.Errorf("%s: receivable amount: %w", op, err))
	}

	merchantPayableMinor, err := model.AmountMinorInt64(merchantPayable)
	if err != nil {
		return merchantEntitlementRecord{}, cerr.InternalError(fmt.Errorf("%s: merchant payable amount: %w", op, err))
	}

	// Option A: merchant payable stays gross and the assessed commission is
	// the merchant transaction fee. The quote fails closed before this call
	// when a non-zero fee is not enabled for Financial Core.
	quote, err := uc.merchantSettlement.QuoteActivation(ctx, contractRow)
	if err != nil {
		return merchantEntitlementRecord{}, fmt.Errorf("%s: assess merchant commission: %w", op, err)
	}

	merchantFeeMinor, err := model.AmountMinorInt64(quote.MerchantTransactionFeeAmountMinor())
	if err != nil {
		return merchantEntitlementRecord{}, cerr.InternalError(fmt.Errorf("%s: merchant transaction fee: %w", op, err))
	}

	input := extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType:                        financialSourceType,
		SourceID:                          contractRow.ID.String(),
		SourceVersion:                     financialSourceVersion(),
		ExternalMerchantID:                merchant.ExternalMerchantID.String(),
		ExternalCustomerID:                customer.ExternalCustomerID.String(),
		Currency:                          string(contractRow.Currency),
		CollectedCashAmountMinor:          cashMinor,
		ReceivableAmountMinor:             receivableMinor,
		MerchantPayableAmountMinor:        merchantPayableMinor,
		CollectedCashPaymentIntentID:      collectedCashPaymentIntentID,
		MerchantTransactionFeeAmountMinor: merchantFeeMinor,
		SettlementDestination:             destination,
	}

	requireRecognition := plan.ActivationMode == checkout.ActivationAfterMerchantFunding ||
		contractRow.PointCheckoutSessionID != nil
	result, err := uc.recordMerchantEntitlementWithFinancialCore(ctx, contractRow, input, requireRecognition)
	if err != nil {
		return merchantEntitlementRecord{}, err
	}

	entitlementID, recognizedAt, err := validateRecordedMerchantEntitlementResult(
		result,
		contractRow,
		requireRecognition,
	)
	if err != nil {
		return merchantEntitlementRecord{}, err
	}

	// Financial Core (FC target draft) does not return a separate receivable id. Existing-receivable
	// collection targets that entitlement; receivable_id is no longer a separate
	// public response field. Persist the entitlement id in both bindings so
	// legacy receivable-gated paths remain durable until they are retired.
	return merchantEntitlementRecord{
		MerchantEntitlementID: entitlementID,
		ReceivableID:          entitlementID.String(),
		RecognizedAt:          recognizedAt,
		Quote:                 quote,
		Point:                 contractRow.PointCheckoutSessionID != nil,
	}, nil
}

// validateMerchantFundingRecognitionTime rejects absent or impossible FC evidence.
// The provider can recognize an earlier instant than the retry or response time.
func validateMerchantFundingRecognitionTime(recognizedAt, createdAt time.Time) error {
	const op = "contractuc.validateMerchantFundingRecognitionTime"

	if recognizedAt.IsZero() {
		return fmt.Errorf("%s: Financial Core recognition timestamp is missing", op)
	}

	if !createdAt.IsZero() && recognizedAt.Before(createdAt.Truncate(time.Microsecond)) {
		return fmt.Errorf("%s: Financial Core recognition predates contract creation", op)
	}

	return nil
}

// pointEntitlementEvidence holds only authoritative, immutable financial facts.
// Transport replay metadata is deliberately excluded.
type pointEntitlementEvidence struct {
	MerchantEntitlementID model.ExternalMerchantEntitlementID
	RecognizedAt          time.Time
}

func (uc *UseCase) recordMerchantEntitlementWithFinancialCore(
	ctx context.Context,
	contractRow model.Contract,
	input extcheckoutpayment.RecordMerchantEntitlementInput,
	requireRecognition bool,
) (extcheckoutpayment.RecordMerchantEntitlementResult, error) {
	const op = "contractuc.UseCase.recordMerchantEntitlementWithFinancialCore"

	if contractRow.PointCheckoutSessionID == nil {
		return uc.checkoutPaymentClient.RecordMerchantEntitlement(ctx, input)
	}

	if uc.financialExecutions == nil {
		return extcheckoutpayment.RecordMerchantEntitlementResult{}, cerr.ServiceUnavailable(
			fmt.Errorf("%s: durable point entitlement execution is not configured", op),
		)
	}

	commandID := merchantEntitlementCommandID(contractRow.ID)
	stable, err := commandreceipt.RunExclusiveWithEvidence(
		ctx,
		uc.pool,
		uc.financialExecutions,
		commandreceipt.ExecutionRequest{
			CommandID: commandID,
			Operation: merchantEntitlementOperation,
			Intent:    input,
			Policy:    commandreceipt.ReplayExactIdempotent,
			Clock:     uc.clock,
		},
		func(ctx context.Context) (pointEntitlementEvidence, error) {
			result, sendErr := uc.checkoutPaymentClient.RecordMerchantEntitlement(ctx, input)
			partial := pointEntitlementEvidence{}
			id := result.MerchantEntitlementID
			if !id.IsZero() {
				partial.MerchantEntitlementID = id
			}
			recognizedAt := result.RecognizedAt.UTC().Truncate(time.Microsecond)
			if !id.IsZero() && validateMerchantFundingRecognitionTime(recognizedAt, contractRow.CreatedAt) == nil {
				partial.RecognizedAt = recognizedAt
			}
			if sendErr != nil {
				return partial, sendErr
			}

			id, recognizedAt, validateErr := validateRecordedMerchantEntitlementResult(
				result,
				contractRow,
				requireRecognition,
			)
			if validateErr != nil {
				return partial, validateErr
			}

			return pointEntitlementEvidence{MerchantEntitlementID: id, RecognizedAt: recognizedAt}, nil
		},
		func(observed pointEntitlementEvidence) map[string]any {
			facts := map[string]any{}
			if !observed.MerchantEntitlementID.IsZero() {
				facts["merchant_entitlement_id"] = observed.MerchantEntitlementID
			}
			if !observed.RecognizedAt.IsZero() {
				facts["recognized_at"] = observed.RecognizedAt
			}
			return facts
		},
	)
	return extcheckoutpayment.RecordMerchantEntitlementResult{
		MerchantEntitlementID: stable.MerchantEntitlementID,
		RecognizedAt:          stable.RecognizedAt,
	}, err
}

// validateRecordedMerchantEntitlementResult rejects incomplete or impossible
// Financial Core evidence. Incomplete success must not be cached as an
// authoritative entitlement result, because a later exact replay can still
// return the original recognition.
func validateRecordedMerchantEntitlementResult(
	result extcheckoutpayment.RecordMerchantEntitlementResult,
	contractRow model.Contract,
	requireRecognition bool,
) (model.ExternalMerchantEntitlementID, time.Time, error) {
	const op = "contractuc.validateRecordedMerchantEntitlementResult"

	entitlementID := result.MerchantEntitlementID
	if entitlementID.IsZero() {
		return model.ExternalMerchantEntitlementID{}, time.Time{}, financialCoreCheckoutPaymentUnavailableError(
			extcheckoutpayment.NewFailure(
				extcheckoutpayment.FailureClassAmbiguous,
				fmt.Errorf("%s: financial core returned invalid merchant entitlement id", op),
			),
		)
	}

	recognizedAt := result.RecognizedAt.UTC().Truncate(time.Microsecond)
	if requireRecognition {
		if err := validateMerchantFundingRecognitionTime(recognizedAt, contractRow.CreatedAt); err != nil {
			return model.ExternalMerchantEntitlementID{}, time.Time{}, financialCoreCheckoutPaymentUnavailableError(
				extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, err),
			)
		}
	}

	return entitlementID, recognizedAt, nil
}

func contractStatusAllowed(status model.ContractStatus, allowed []model.ContractStatus) bool {
	for _, candidate := range allowed {
		if status == candidate {
			return true
		}
	}

	return false
}

func contractHasFinancialRecognition(contractRow model.Contract) bool {
	return contractRow.FinancialMerchantEntitlementID != nil &&
		!contractRow.FinancialMerchantEntitlementID.IsZero()
}

const merchantEntitlementOperation = "merchant_entitlement.record"

func merchantEntitlementCommandID(contractID model.ContractID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-entitlement.v1:"+contractID.String()))
}

func (uc *UseCase) requirePointEntitlementConflictFreeTx(ctx context.Context, tx repo.Tx, contractRow model.Contract) error {
	const op = "contractuc.UseCase.requirePointEntitlementConflictFreeTx"
	if contractRow.PointCheckoutSessionID == nil {
		return nil
	}

	if uc.financialExecutions == nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: durable point entitlement execution is not configured", op))
	}

	return commandreceipt.RequireNoFinancialConflictTx(
		ctx,
		tx,
		uc.financialExecutions,
		merchantEntitlementCommandID(contractRow.ID),
		merchantEntitlementOperation,
	)
}
