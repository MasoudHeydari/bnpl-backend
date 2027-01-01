package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPrepareInitialMerchantSubmissionRequiresExplicitCurrentEvidence(t *testing.T) {
	at := time.Unix(1780000000, 0).UTC()
	owner := ExternalMerchantID{1}
	d, err := NewMerchantOnboardingDraft(MerchantOnboardingDraftID{1}, owner, SubjectID{1}, at)
	require.NoError(t, err)
	yes, no := true, false
	individual, company, unknown, unsupported := IndividualMerchantType, LegalEntityMerchantType, UnknownMerchantType, MerchantType("unsupported")
	registered, incomplete := CompletedBaseRegistration, NotCompletedBaseRegistration
	facts := InitialMerchantRegistrationFacts{
		Owner: owner, MerchantType: &individual, BaseRegistration: &registered, HasPhysicalOutlet: &no,
		MerchantVersion: 8, ObservedAt: at,
	}
	current := SalesChannelSnapshot{
		ID: "synthetic-social", ExternalMerchantID: owner, Kind: SocialMediaSalesChannel, Status: ActiveSalesChannel,
		ReferenceVersion: "1", DestinationRevision: "same-account", ObservedAt: at,
	}
	selection := current
	d.Selection = &selection
	current.ReferenceVersion = "2"
	snapshot, err := d.PrepareInitialSubmission(1, facts, current)
	require.NoError(t, err)
	require.Equal(t, MerchantOnboardingSubmissionSchema, snapshot.Schema)
	require.Equal(t, int64(8), snapshot.MerchantVersion)
	require.Equal(t, current, snapshot.Channel)

	for name, outcome := range map[string]struct {
		set  func(*InitialMerchantRegistrationFacts)
		want error
	}{
		"unknown branch":                   {func(f *InitialMerchantRegistrationFacts) { f.HasPhysicalOutlet = nil }, nil},
		"has physical branch":              {func(f *InitialMerchantRegistrationFacts) { f.HasPhysicalOutlet = &yes }, nil},
		"unknown registration":             {func(f *InitialMerchantRegistrationFacts) { f.BaseRegistration = nil }, ErrOnboardingRegistrationUnknown},
		"registration incomplete":          {func(f *InitialMerchantRegistrationFacts) { f.BaseRegistration = &incomplete }, ErrOnboardingRegistrationIneligible},
		"other owner":                      {func(f *InitialMerchantRegistrationFacts) { f.Owner = ExternalMerchantID{2} }, ErrOnboardingRegistrationUnknown},
		"legal entity":                     {func(f *InitialMerchantRegistrationFacts) { f.MerchantType = &company }, nil},
		"legal entity with outlet":         {func(f *InitialMerchantRegistrationFacts) { f.MerchantType = &company; f.HasPhysicalOutlet = &yes }, nil},
		"legal entity with unknown outlet": {func(f *InitialMerchantRegistrationFacts) { f.MerchantType = &company; f.HasPhysicalOutlet = nil }, nil},
		"unknown type":                     {func(f *InitialMerchantRegistrationFacts) { f.MerchantType = &unknown }, ErrOnboardingRegistrationUnknown},
		"missing type":                     {func(f *InitialMerchantRegistrationFacts) { f.MerchantType = nil }, ErrOnboardingRegistrationUnknown},
		"unsupported type":                 {func(f *InitialMerchantRegistrationFacts) { f.MerchantType = &unsupported }, ErrOnboardingRegistrationIneligible},
	} {
		t.Run(name, func(t *testing.T) {
			modified := facts
			outcome.set(&modified)
			_, err := d.PrepareInitialSubmission(1, modified, current)
			if outcome.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, outcome.want)
			}
		})
	}

	_, err = d.PrepareInitialSubmission(2, facts, current)
	require.ErrorIs(t, err, ErrOnboardingDraftChanged)
	current.DestinationRevision = "different-account"
	_, err = d.PrepareInitialSubmission(1, facts, current)
	require.ErrorIs(t, err, ErrSalesChannelDestinationChanged)
}
