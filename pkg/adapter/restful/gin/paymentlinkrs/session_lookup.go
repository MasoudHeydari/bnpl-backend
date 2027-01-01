package paymentlinkrs

import (
	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// resolveOwnedSessionParams performs the shared Outlet link and customer
// lookups; transport parsing and UseCase input construction remain in serdser.go.
func (rs *resource) resolveOwnedSessionParams(
	c *gin.Context,
	op string,
) (model.MerchantPaymentLink, model.ExternalCustomerID, model.CheckoutSessionToken, bool) {
	authCtx, ok := checkoutAuth(c, op)
	if !ok {
		return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
	}

	var link model.MerchantPaymentLink

	if token := publicLinkToken(c); token != "" {
		var err error

		link, err = rs.paymentLink.LoadHistoricalByPublicToken(c.Request.Context(), token)
		if err != nil {
			serdser.SerErr(c, err)
			return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
		}
	}

	sessionToken, ok := ownedSessionToken(c)
	if !ok {
		return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
	}

	externalCustomerID, err := rs.checkoutSession.ExternalCustomerIDForSubject(
		c.Request.Context(),
		authCtx.SubjectID.AsExternalSubjectID(),
	)
	if err != nil {
		serdser.SerErr(c, err)
		return model.MerchantPaymentLink{}, model.ExternalCustomerID{}, "", false
	}

	return link, externalCustomerID, sessionToken, true
}
