package creditallocationrs

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func bad(c *gin.Context, field string) {
	serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("invalid %s", field)))
}

func jsonBodyError(c *gin.Context, err error) {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		serdser.SerErr(c, cerr.NewPublic(cerr.CodePayloadTooLarge, cerr.DefaultMessageKey(cerr.CodePayloadTooLarge), nil, cerr.Details{}))
		return
	}
	// Do not log decoder errors that could include imported identity data.
	bad(c, "body")
}

func errUnsupportedJSONMedia() error {
	return cerr.NewPublic(cerr.CodeUnsupportedMediaType, cerr.DefaultMessageKey(cerr.CodeUnsupportedMediaType), nil, cerr.Details{})
}
