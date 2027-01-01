package shortlinkrs

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func requireHost(expectedHost string) gin.HandlerFunc {
	expected := strings.ToLower(strings.TrimSpace(expectedHost))
	return func(c *gin.Context) {
		host := strings.ToLower(c.Request.Host)
		if i := strings.IndexByte(host, ':'); i >= 0 {
			host = host[:i]
		}

		if host != expected {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		c.Next()
	}
}
