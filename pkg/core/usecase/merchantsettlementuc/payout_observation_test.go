package merchantsettlementuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

func TestAssessPayoutObservation(t *testing.T) {
	t.Parallel()
	payout, allocation, attempt := uuid.New(), uuid.New(), uuid.New()
	accepted := extmerchantsettlement.SettlementAcceptance{
		AllocationID: allocation.String(), PayoutID: payout.String(), PayoutAttemptID: attempt.String(),
	}
	base := time.Unix(1000, 0).UTC()
	point := func(status extmerchantsettlement.PayoutStatus, delta time.Duration) extmerchantsettlement.PayoutStatusObservation {
		at := base.Add(delta)
		return extmerchantsettlement.PayoutStatusObservation{PayoutID: payout, AllocationID: allocation, AttemptID: &attempt, Status: status, ChangedAt: &at}
	}
	prev := point(extmerchantsettlement.PayoutSucceeded, 0)
	for _, c := range []struct {
		name     string
		previous extmerchantsettlement.PayoutStatusObservation
		next     extmerchantsettlement.PayoutStatusObservation
		want     payoutObservationDisposition
	}{
		{"duplicate", prev, prev, payoutObservationDuplicate},
		{"stale", prev, point(extmerchantsettlement.PayoutProcessing, -time.Nanosecond), payoutObservationStale},
		{"same instant reversal", prev, point(extmerchantsettlement.PayoutReversed, 0), payoutObservationConflict},
		{"reversal after success", prev, point(extmerchantsettlement.PayoutReversed, time.Nanosecond), payoutObservationAdvance},
		{"unknown after success", prev, point(extmerchantsettlement.PayoutUnknown, time.Second), payoutObservationConflict},
		{"failed after success", prev, point(extmerchantsettlement.PayoutFailed, time.Second), payoutObservationConflict},
		{"no retry after failure", point(extmerchantsettlement.PayoutFailed, 0), point(extmerchantsettlement.PayoutProcessing, time.Second), payoutObservationConflict},
		{"no retry after cancellation", point(extmerchantsettlement.PayoutCancelled, 0), point(extmerchantsettlement.PayoutProcessing, time.Second), payoutObservationConflict},
		{"no retry after reversal", point(extmerchantsettlement.PayoutReversed, 0), point(extmerchantsettlement.PayoutSucceeded, time.Second), payoutObservationConflict},
		{"requested after unknown", point(extmerchantsettlement.PayoutUnknown, 0), point(extmerchantsettlement.PayoutRequested, time.Second), payoutObservationAdvance},
		{"processing after unknown", point(extmerchantsettlement.PayoutUnknown, 0), point(extmerchantsettlement.PayoutProcessing, time.Second), payoutObservationAdvance},
		{"skipped intermediate states", point(extmerchantsettlement.PayoutRequested, 0), point(extmerchantsettlement.PayoutSucceeded, time.Second), payoutObservationAdvance},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, assessPayoutObservation(accepted, &c.previous, c.next))
		})
	}
	unknownTime := point(extmerchantsettlement.PayoutSucceeded, 0)
	unknownTime.ChangedAt = nil
	require.Equal(t, payoutObservationUnordered, assessPayoutObservation(accepted, nil, unknownTime))
	require.Equal(t, payoutObservationUnordered, assessPayoutObservation(accepted, &prev, unknownTime))
	withoutAttempt := point(extmerchantsettlement.PayoutReversed, time.Second)
	withoutAttempt.AttemptID = nil
	require.Equal(t, payoutObservationAdvance, assessPayoutObservation(accepted, &prev, withoutAttempt))
	differentAttempt := uuid.New()
	withoutAttempt.AttemptID = &differentAttempt
	require.Equal(t, payoutObservationConflict, assessPayoutObservation(accepted, &prev, withoutAttempt))
	withoutAttempt.AttemptID = nil
	withoutAttempt.AllocationID = uuid.New()
	require.Equal(t, payoutObservationConflict, assessPayoutObservation(accepted, &prev, withoutAttempt))
}
