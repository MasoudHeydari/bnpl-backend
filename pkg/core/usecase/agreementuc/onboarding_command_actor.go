package agreementuc

import (
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// agreementCommandActor records provenance, not authenticated permissions.
// Automated activation uses the already committed consent's actor and scope.
type agreementCommandActor struct {
	SubjectID model.SubjectID
	TenantID  model.TenantID
	ContextID model.ContextID
}

func agreementActorFromAuth(auth permission.AuthContext) agreementCommandActor {
	return agreementCommandActor{SubjectID: auth.SubjectID, TenantID: auth.TenantID, ContextID: auth.ContextID}
}

func agreementActorFromConsent(consent model.MerchantOnboardingConsent) agreementCommandActor {
	return agreementCommandActor{SubjectID: consent.Actor, TenantID: consent.Tenant, ContextID: consent.Context}
}

func (a agreementCommandActor) valid() bool {
	return !a.SubjectID.IsZero() && !a.TenantID.IsZero() && !a.ContextID.IsZero()
}
