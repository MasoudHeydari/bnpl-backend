package serdser

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
)

// RequireCommandID accepts exactly one canonical nonzero UUID idempotency key.
func RequireCommandID(c *gin.Context) (uuid.UUID, bool) {
	values := c.Request.Header.Values(header.IdempotencyKey)
	if len(values) != 1 {
		SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")
		return uuid.Nil, false
	}

	id, err := uuid.Parse(values[0])
	if err != nil || id == uuid.Nil || id.String() != values[0] {
		SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_invalid")
		return uuid.Nil, false
	}

	return id, true
}
