// Package merchantsettlementuc assesses BNPL merchant commission at contract
// activation, freezes the merchant settlement plan, and pays it out through
// Financial Core.
//
// Amounts follow Option A: the merchant entitlement records the full gross as
// merchant payable and the assessed commission as merchant transaction fee;
// the settlement plan distributes Net = Gross − Commission. A non-zero
// commission is never sent to Financial Core unless the deployment explicitly
// enables it after Financial Core confirms Option A semantics; otherwise
// activation fails closed (there is no zero-commission fallback).
//
// The settlement anchor is the authoritative contract activation instant.
// Due dates are computed once at planning time on the Jalali calendar in
// Asia/Tehran without holiday adjustment.
//
// Financial Core is never called inside a database transaction. Settlement
// installments are claimed with a lease, executed with an idempotency key that
// is stable per installment, marked sent, and reconciled through GetStatus.
// When Financial Core reports the capability as unsupported, installments are
// released and never marked settled locally.
package merchantsettlementuc
