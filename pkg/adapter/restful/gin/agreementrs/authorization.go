package agreementrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// loadPartnerAgreement loads the agreement named by the path and verifies it
// belongs to the business partner named by the path. An agreement of another
// party is reported as not found.
func (rs *resource) loadPartnerAgreement(c *gin.Context) (agreementuc.Detail, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return agreementuc.Detail{}, false
	}

	agreementID, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return agreementuc.Detail{}, false
	}

	detail, err := rs.uc.GetPartnerAgreement(c.Request.Context(), partnerID, agreementID)
	if err != nil {
		serdser.SerErr(c, err)

		return agreementuc.Detail{}, false
	}

	if !belongsToPartner(detail.Agreement, partnerID) {
		serdser.SerErr(c, errAgreementNotFound())

		return agreementuc.Detail{}, false
	}

	return detail, true
}

// belongsToPartner reports whether the agreement is a guarantee of partnerID.
func belongsToPartner(agreement model.Agreement, partnerID model.BusinessPartnerID) bool {
	return agreement.BusinessPartnerID != nil && *agreement.BusinessPartnerID == partnerID
}

func hasPlatformAgreementRead(c *gin.Context) bool {
	auth, ok := permission.FromContext(c.Request.Context())
	return ok && auth.HasAnyPermission(permission.AgreementsReadAny)
}
