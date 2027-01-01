// Package agreementuc implements the lifecycle of legal agreements between
// BNPL and a merchant (cooperation) or a business partner (organizational
// credit guarantee).
//
// Templates are versioned HTML. A published version is immutable. An agreement
// is generated from the template's active published version: the HTML is
// rendered with the frozen party and terms snapshots, converted to PDF, stored
// once in object storage, and its SHA-256 is recorded. From then on the stored
// blob is the only source of the agreement document; it is never re-rendered,
// so later template changes cannot alter what was signed.
//
// An agreement activates only when the required number of distinct signers
// accepted the exact document hash and template version. Every signer needs an
// approved, currently valid SigningAuthority for the agreement's party;
// authentication or a panel role alone never implies the power to sign. Any
// missing or failing check rejects the acceptance (fail closed).
//
// Generation, activation, expiry, and termination record immutable Decisions
// and are idempotent through a required command id. The package also provides
// the Agreement-backed GuaranteeValidator that proves a business partner has
// an effective, fully accepted guarantee with spare capacity.
package agreementuc
