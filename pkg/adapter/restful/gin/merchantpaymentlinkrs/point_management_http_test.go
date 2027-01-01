package merchantpaymentlinkrs

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMerchantPaymentLinkListRejectsInvalidPointID(t *testing.T) {
	t.Parallel()

	ctx, _, _ := pointIssueRequestContext(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/merchant/payment-links?acceptance_point_id=not-a-uuid", nil).WithContext(ctx)

	rs := &resource{}
	rs.List(c)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "payment_link_token")
}
