package decisionrs

import (
	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// RegisterOptions configures checkout decision route registration.
type RegisterOptions struct{}

// Register formerly attached POST /checkout-decisions. Phase 5 removed that
// direct POS Decision API; Partner Checkout Session is the only origination
// path. The hook remains so composition-root options stay stable while callers
// migrate off the deleted route.
func Register(_ *gin.RouterGroup, _ *decisionuc.UseCase, _ RegisterOptions) {}
