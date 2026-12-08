package serdser

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
)

func TestRequireCommandIDAcceptsOneCanonicalNonzeroUUID(t *testing.T) {
	id := uuid.New()
	for _, tc := range []struct {
		name   string
		values []string
		ok     bool
	}{
		{name: "present", values: []string{id.String()}, ok: true},
		{name: "absent"},
		{name: "zero", values: []string{uuid.Nil.String()}},
		{name: "duplicate", values: []string{id.String(), id.String()}},
		{name: "malformed", values: []string{"not-a-command-id"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			for _, value := range tc.values {
				c.Request.Header.Add(header.IdempotencyKey, value)
			}

			got, ok := RequireCommandID(c)
			require.Equal(t, tc.ok, ok)
			if tc.ok {
				require.Equal(t, id, got)
			} else {
				require.Equal(t, uuid.Nil, got)
			}
		})
	}
}
