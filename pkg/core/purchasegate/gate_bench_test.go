package purchasegate_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
)

func BenchmarkEvaluateActiveOrganizational(b *testing.B) {
	scope := model.OrganizationalCreditScope
	status := model.ActiveBusinessPartnerMembershipStatus
	membershipID := model.BusinessPartnerMembershipID(uuid.New())
	state := model.CreditOwnerCreditState{
		CreditOwnerID:        model.CreditOwnerID(uuid.New()),
		ActiveScope:          &scope,
		OpenMembershipID:     &membershipID,
		OpenMembershipStatus: &status,
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		allowed, reason := purchasegate.Evaluate(state)
		if !allowed || reason != purchasegate.ReasonNone {
			b.Fatal(allowed, reason)
		}
	}
}

func BenchmarkEvaluateSuspended(b *testing.B) {
	scope := model.OrganizationalCreditScope
	status := model.SuspendedBusinessPartnerMembershipStatus
	membershipID := model.BusinessPartnerMembershipID(uuid.New())
	state := model.CreditOwnerCreditState{
		CreditOwnerID:        model.CreditOwnerID(uuid.New()),
		ActiveScope:          &scope,
		OpenMembershipID:     &membershipID,
		OpenMembershipStatus: &status,
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		allowed, reason := purchasegate.Evaluate(state)
		if allowed || reason != purchasegate.ReasonMembershipSuspended {
			b.Fatal(allowed, reason)
		}
	}
}
