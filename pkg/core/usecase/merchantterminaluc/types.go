package merchantterminaluc

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GetActiveCredential describes the active API key of a terminal without the
// secret.
type GetActiveCredential struct {
	// CredentialID identifies the active credential.
	CredentialID model.MerchantTerminalCredentialID

	// Version is the active credential version.
	Version int64

	// ActivatedAt is when the credential became active.
	ActivatedAt time.Time
}

// GetTerminal is the merchant-facing view of one terminal.
//
// It never includes plaintext api_key: keys are show-once at Provision/Rotate
// and only a verifier is stored, so GET cannot recover the secret.
type GetTerminal struct {
	// ExternalMerchantID is the owning merchant.
	ExternalMerchantID model.ExternalMerchantID

	// TerminalID is the public terminal identifier.
	TerminalID model.TerminalID

	// Status is the current terminal lifecycle state.
	Status model.MerchantTerminalStatus

	// CreatedAt is when the terminal was created.
	CreatedAt time.Time

	// UpdatedAt is when the terminal was last modified.
	UpdatedAt time.Time

	// ActiveCredential is the current active credential, when one exists.
	ActiveCredential *GetActiveCredential

	// Retiring describes a superseded credential still inside its grace period.
	Retiring *RetiringCredential
}

// RetiringCredential describes the credential superseded by a rotation.
type RetiringCredential struct {
	// CredentialID identifies the superseded credential.
	CredentialID model.MerchantTerminalCredentialID

	// Version is the superseded credential version.
	Version int64

	// RetireAt is the deadline until which the superseded credential is accepted.
	RetireAt time.Time
}
