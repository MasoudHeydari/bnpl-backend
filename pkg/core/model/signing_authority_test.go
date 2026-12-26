package model_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func validSigningAuthority() model.SigningAuthority {
	return model.SigningAuthority{
		ID:                model.SigningAuthorityID(uuid.New()),
		SubjectID:         model.SubjectID(uuid.New()),
		PartyType:         model.MerchantAgreementPartyType,
		PartyID:           uuid.New(),
		Title:             "CEO",
		AuthorityScope:    "all agreements",
		ValidFrom:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		EvidenceReference: "official gazette 123",
		Status:            model.PendingReviewSigningAuthorityStatus,
	}
}

func TestSigningAuthorityStatusCanTransitionTo(t *testing.T) {
	t.Parallel()

	const (
		pending  = model.PendingReviewSigningAuthorityStatus
		approved = model.ApprovedSigningAuthorityStatus
		rejected = model.RejectedSigningAuthorityStatus
		expired  = model.ExpiredSigningAuthorityStatus
		revoked  = model.RevokedSigningAuthorityStatus
	)

	allowed := map[model.SigningAuthorityStatus][]model.SigningAuthorityStatus{
		pending:  {approved, rejected, revoked, expired},
		approved: {expired, revoked},
		rejected: {},
		expired:  {},
		revoked:  {},
	}

	all := []model.SigningAuthorityStatus{pending, approved, rejected, expired, revoked}

	for from, targets := range allowed {
		permitted := make(map[model.SigningAuthorityStatus]bool, len(targets))
		for _, target := range targets {
			permitted[target] = true
		}

		for _, to := range all {
			if from == to {
				continue
			}

			require.Equalf(t, permitted[to], from.CanTransitionTo(to), "%s -> %s", from, to)
		}
	}

	require.True(t, rejected.IsTerminal())
	require.False(t, approved.IsTerminal())
	require.False(t, model.SigningAuthorityStatus("active").IsValid())
}

func TestSigningAuthorityValidate(t *testing.T) {
	t.Parallel()

	require.NoError(t, validSigningAuthority().Validate())

	approved := validSigningAuthority()
	approved.Status = model.ApprovedSigningAuthorityStatus
	require.NoError(t, approved.Validate())

	tests := []struct {
		name    string
		mutate  func(*model.SigningAuthority)
		wantErr error
	}{
		{name: "zero subject", mutate: func(a *model.SigningAuthority) { a.SubjectID = model.SubjectID{} }, wantErr: model.ErrInvalidSigningAuthority},
		{name: "unknown party type", mutate: func(a *model.SigningAuthority) { a.PartyType = "customer" }, wantErr: model.ErrInvalidAgreementPartyType},
		{name: "zero party id", mutate: func(a *model.SigningAuthority) { a.PartyID = uuid.Nil }, wantErr: model.ErrInvalidSigningAuthority},
		{name: "zero valid from", mutate: func(a *model.SigningAuthority) { a.ValidFrom = time.Time{} }, wantErr: model.ErrInvalidSigningAuthority},
		{
			name: "valid to not after valid from",
			mutate: func(a *model.SigningAuthority) {
				to := a.ValidFrom
				a.ValidTo = &to
			},
			wantErr: model.ErrInvalidSigningAuthority,
		},
		{name: "unknown status", mutate: func(a *model.SigningAuthority) { a.Status = "active" }, wantErr: model.ErrInvalidSigningAuthorityStatus},
		{
			name: "approved without evidence",
			mutate: func(a *model.SigningAuthority) {
				a.Status = model.ApprovedSigningAuthorityStatus
				a.EvidenceReference = ""
				a.EvidenceStorageKey = ""
			},
			wantErr: model.ErrInvalidSigningAuthority,
		},
		{
			name: "title too long",
			mutate: func(a *model.SigningAuthority) {
				a.Title = strings.Repeat("x", model.MaxSigningAuthorityTextRunes+1)
			},
			wantErr: model.ErrInvalidSigningAuthority,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			authority := validSigningAuthority()
			tt.mutate(&authority)

			require.ErrorIs(t, authority.Validate(), tt.wantErr)
		})
	}
}

func TestSigningAuthorityHasPartyBinding(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	authority := validSigningAuthority()
	authority.Status = model.ApprovedSigningAuthorityStatus
	authority.ValidFrom = from
	authority.ValidTo = &to

	inside := from.Add(24 * time.Hour)

	require.True(t, authority.HasPartyBinding(authority.SubjectID, authority.PartyType, authority.PartyID, inside))
	require.True(t, authority.IsValidAt(from))
	require.False(t, authority.IsValidAt(from.Add(-time.Second)))
	require.False(t, authority.IsValidAt(to))

	require.False(t, authority.HasPartyBinding(model.SubjectID(uuid.New()), authority.PartyType, authority.PartyID, inside), "other subject")
	require.False(t, authority.HasPartyBinding(authority.SubjectID, authority.PartyType, uuid.New(), inside), "other party")
	require.False(t, authority.HasPartyBinding(authority.SubjectID, model.BusinessPartnerAgreementPartyType, authority.PartyID, inside), "other party type")

	for _, status := range []model.SigningAuthorityStatus{
		model.PendingReviewSigningAuthorityStatus,
		model.RejectedSigningAuthorityStatus,
		model.ExpiredSigningAuthorityStatus,
		model.RevokedSigningAuthorityStatus,
	} {
		notApproved := authority
		notApproved.Status = status

		require.Falsef(t, notApproved.HasPartyBinding(authority.SubjectID, authority.PartyType, authority.PartyID, inside), "status %s", status)
	}

	openEnded := authority
	openEnded.ValidTo = nil
	require.True(t, openEnded.IsValidAt(to.Add(1000*time.Hour)))
}
