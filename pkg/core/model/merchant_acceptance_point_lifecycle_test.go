package model

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAcceptancePointLocalParticipationTransition(t *testing.T) {
	point := MerchantAcceptancePoint{
		ID:                MerchantAcceptancePointID(uuid.New()),
		MerchantProfileID: MerchantProfileID(uuid.New()),
		Status:            PendingReadinessAcceptancePointStatus,
		SalesChannel:      SalesChannelSnapshot{Status: ActiveSalesChannel},
	}
	now := time.Unix(1770000000, 0)
	actor := SubjectID(uuid.New())
	command := uuid.New()
	suspend, err := point.NewTransition(SuspendedAcceptancePointStatus, actor, command, now)
	require.NoError(t, err)
	require.Equal(t, int64(1), suspend.Revision)
	require.Equal(t, PendingReadinessAcceptancePointStatus, suspend.From)
	require.Equal(t, PendingReadinessAcceptancePointStatus, point.Status)
	require.Equal(t, ActiveSalesChannel, point.SalesChannel.Status)

	point.Status = suspend.To
	point.LifecycleRevision = suspend.Revision
	reopen, err := point.NewTransition(PendingReadinessAcceptancePointStatus, actor, command, now)
	require.NoError(t, err)
	require.Equal(t, int64(2), reopen.Revision)

	_, err = point.NewTransition("active", actor, command, now)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)

	point.Status = TerminatedAcceptancePointStatus
	_, err = point.NewTransition(PendingReadinessAcceptancePointStatus, actor, command, now)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)
}

func TestAcceptancePointActivationUsesExactEvidence(t *testing.T) {
	now := time.Unix(1780000000, 0)
	profile := MerchantProfile{
		ID: MerchantProfileID(uuid.New()), ExternalMerchantID: ExternalMerchantID(uuid.New()), Status: PendingReviewMerchantStatus,
	}
	channel := SalesChannelSnapshot{
		ID: "test-website", ExternalMerchantID: profile.ExternalMerchantID, Kind: WebsiteSalesChannel, Status: ActiveSalesChannel,
		ReferenceVersion: "1", DestinationRevision: "same", ObservedAt: now.Add(-time.Hour),
	}
	point, err := NewMerchantAcceptancePoint(MerchantAcceptancePointID(uuid.New()), profile, channel.ID, channel)
	require.NoError(t, err)

	doc := func(digest string) PointOfferAgreementFreeze {
		return PointOfferAgreementFreeze{
			ID: AgreementID(uuid.New()), TemplateID: AgreementTemplateID(uuid.New()), TemplateVersion: 1, DocumentSHA256: digest,
		}
	}
	channel.ReferenceVersion = "2"
	channel.ObservedAt = now.Add(-time.Second)
	evidence := PointActivationEvidence{
		Master:                   doc(strings.Repeat("a", 64)),
		MasterConsentCommandID:   uuid.New(),
		MerchantReferenceVersion: 2, MerchantObservedAt: now.Add(-time.Second), Channel: channel,
		SettlementDestination: SettlementDestinationReference{
			ID: ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: now.Add(-time.Second),
		},
	}
	limits := PointPurchaseLimits{
		Currency: "IRR", MaxPurchaseAmountMinor: 10000, MaxRepaymentTenureMonths: 3,
		EnableInstallments: true, ProvisioningPolicy: AgreementPolicyRef{ID: "provisioning", Version: "1"},
	}
	evidence.Plans = []PointActivationPlanEvidence{{
		PointActivationPlanSelection: PointActivationPlanSelection{PlanID: FinancingPlanID{1}, PlanVersionID: FinancingPlanVersionID(uuid.New())},
		Annex:                        doc(strings.Repeat("b", 64)), AnnexConsentCommandID: uuid.New(),
		ApprovalRevision: 1, CommissionPolicy: AgreementPolicyRef{ID: "point-commission", Version: "3"}, SettlementPolicy: AgreementPolicyRef{ID: "point-settlement", Version: "4"},
		AcceptedPurchaseLimits: limits, CurrentPurchaseLimits: limits,
	}}
	actor := SubjectID(uuid.New())
	command := uuid.New()

	event, err := point.NewActivation(evidence, actor, command, now)
	require.NoError(t, err)
	require.Equal(t, ActiveAcceptancePointStatus, event.To)
	require.Equal(t, int64(1), event.Revision)
	require.Equal(t, evidence.MasterConsentCommandID, event.Activation.MasterConsentCommandID)
	require.Equal(t, evidence.SettlementDestination.ID, event.Activation.SettlementDestination.ID)
	require.EqualValues(t, 2, event.Activation.MerchantReferenceVersion)
	require.Equal(t, PendingReadinessAcceptancePointStatus, point.Status)

	_, err = point.NewTransition(ActiveAcceptancePointStatus, actor, command, now)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)

	for name, modify := range map[string]func(*PointActivationEvidence){
		"missing consent":                 func(e *PointActivationEvidence) { e.Plans[0].AnnexConsentCommandID = uuid.Nil },
		"duplicate consent":               func(e *PointActivationEvidence) { e.Plans[0].AnnexConsentCommandID = e.MasterConsentCommandID },
		"missing document digest":         func(e *PointActivationEvidence) { e.Master.DocumentSHA256 = "" },
		"missing plan version":            func(e *PointActivationEvidence) { e.Plans[0].PlanVersionID = FinancingPlanVersionID{} },
		"missing approval":                func(e *PointActivationEvidence) { e.Plans[0].ApprovalRevision = 0 },
		"missing merchant revision":       func(e *PointActivationEvidence) { e.MerchantReferenceVersion = 0 },
		"wrong merchant":                  func(e *PointActivationEvidence) { e.Channel.ExternalMerchantID = ExternalMerchantID(uuid.New()) },
		"changed destination":             func(e *PointActivationEvidence) { e.Channel.DestinationRevision = "new" },
		"future FC observation":           func(e *PointActivationEvidence) { e.SettlementDestination.ObservedAt = now.Add(time.Second) },
		"missing FC destination version":  func(e *PointActivationEvidence) { e.SettlementDestination.Version = 0 },
		"missing point settlement policy": func(e *PointActivationEvidence) { e.Plans[0].SettlementPolicy.Version = "" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := evidence
			changed.Plans = append([]PointActivationPlanEvidence(nil), evidence.Plans...)
			modify(&changed)
			_, err := point.NewActivation(changed, actor, command, now)
			require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)
		})
	}

	suspended := point
	suspended.Status = SuspendedAcceptancePointStatus
	_, err = suspended.NewActivation(evidence, actor, command, now)
	require.ErrorIs(t, err, ErrInvalidAcceptancePointTransition)

	activated := point
	activated.Status = ActiveAcceptancePointStatus
	activated.LifecycleRevision = 1
	suspension, err := activated.NewTransition(SuspendedAcceptancePointStatus, actor, uuid.New(), now)
	require.NoError(t, err)
	require.Equal(t, ActiveAcceptancePointStatus, suspension.From)
	require.EqualValues(t, 2, suspension.Revision)
	require.Nil(t, suspension.Activation)
}
