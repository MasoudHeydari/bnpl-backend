package model

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSepRetryConsentBindsModeAndExplicitEvidence(t *testing.T) {
	t.Parallel()

	valid := SepRetryConsent{
		OperationID:       uuid.New(),
		Mode:              SepRetryUnresolvedAfterWindow,
		DisclosureVersion: "sep-unknown-after-window-v1",
		EvidenceSHA256:    strings.Repeat("a", 64),
		Confirmed:         true,
	}
	require.NoError(t, valid.Validate())
	neverDispatched := valid
	neverDispatched.Mode = SepRetryNeverDispatched
	neverDispatched.DisclosureVersion = "sep-never-dispatched-v1"
	require.NoError(t, neverDispatched.Validate())

	for _, tc := range []struct {
		name string
		edit func(*SepRetryConsent)
	}{
		{"missing operation", func(c *SepRetryConsent) { c.OperationID = uuid.Nil }},
		{"not confirmed", func(c *SepRetryConsent) { c.Confirmed = false }},
		{"unknown mode", func(c *SepRetryConsent) { c.Mode = "" }},
		{"wrong disclosure", func(c *SepRetryConsent) { c.DisclosureVersion = "sep-never-dispatched-v1" }},
		{"digest too short", func(c *SepRetryConsent) { c.EvidenceSHA256 = strings.Repeat("a", 62) }},
		{"digest uppercase", func(c *SepRetryConsent) { c.EvidenceSHA256 = strings.Repeat("A", 64) }},
		{"digest nonhex", func(c *SepRetryConsent) { c.EvidenceSHA256 = strings.Repeat("z", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			tc.edit(&c)
			require.Error(t, c.Validate())
		})
	}
}

func TestSepRetryAdmissionRequiresExactPredecessorAndConsumption(t *testing.T) {
	t.Parallel()

	previousIntent, previousAttempt := uuid.NewString(), uuid.NewString()
	replacementIntent, replacementAttempt := uuid.NewString(), uuid.NewString()
	recorded := SepRetryAdmission{
		ID:                       uuid.NewString(),
		PreviousPaymentAttemptID: previousAttempt,
		AcceptedAt:               time.Now().UTC(),
		Mode:                     SepRetryUnresolvedAfterWindow,
		Status:                   SepRetryRecordedUnconsumed,
	}
	require.NoError(t, recorded.Validate(previousIntent, previousAttempt, recorded.Mode))

	consumed := recorded
	consumed.Status = SepRetryConsumed
	consumed.ReplacementPaymentIntentID = &replacementIntent
	consumed.ReplacementPaymentAttemptID = &replacementAttempt
	require.NoError(t, consumed.Validate(previousIntent, previousAttempt, recorded.Mode))
	require.Error(t, consumed.Validate(previousIntent, uuid.NewString(), recorded.Mode))
	require.Error(t, consumed.Validate(previousIntent, previousAttempt, SepRetryNeverDispatched))

	for _, tc := range []struct {
		name string
		edit func(*SepRetryAdmission)
	}{
		{"missing admission", func(a *SepRetryAdmission) { a.ID = "" }},
		{"missing time", func(a *SepRetryAdmission) { a.AcceptedAt = time.Time{} }},
		{"different predecessor", func(a *SepRetryAdmission) { a.PreviousPaymentAttemptID = uuid.NewString() }},
		{"unknown admission status", func(a *SepRetryAdmission) { a.Status = "" }},
		{"unconsumed has handles", func(a *SepRetryAdmission) { a.Status = SepRetryRecordedUnconsumed }},
		{"consumed lacks intent", func(a *SepRetryAdmission) { a.ReplacementPaymentIntentID = nil }},
		{"consumed lacks attempt", func(a *SepRetryAdmission) { a.ReplacementPaymentAttemptID = nil }},
		{"consumed reuses previous intent", func(a *SepRetryAdmission) { a.ReplacementPaymentIntentID = &previousIntent }},
		{"consumed reuses previous attempt", func(a *SepRetryAdmission) { a.ReplacementPaymentAttemptID = &previousAttempt }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := consumed
			tc.edit(&a)
			require.Error(t, a.Validate(previousIntent, previousAttempt, recorded.Mode))
		})
	}
}
