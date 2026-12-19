// Package grpc implements the Merchant Settlement port against the proposed
// Financial Core MerchantSettlementService.
//
// Financial Core has not shipped this service yet. An Unimplemented status is
// mapped to merchantsettlement.ErrNotSupported so callers fail closed and never
// mark installments settled locally. Deadlines and transport failures are
// returned as ambiguous errors; callers reconcile with the same idempotency key.
package grpc
