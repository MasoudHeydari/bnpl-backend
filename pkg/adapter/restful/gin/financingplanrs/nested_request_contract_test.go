package financingplanrs

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin/binding"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

func TestFinancingScheduleRequestPreservesBindingContract(t *testing.T) {
	for _, raw := range []string{`{}`, `{"schedule":null}`, `{"schedule":{}}`, `{"schedule":{"installments":[]}}`, `{"schedule":{"installments":null}}`, `{"schedule":{"installments":[{"sequence":1,"due_kind":"at_purchase"},{"sequence":2,"due_kind":"months_after_purchase","months":1,"unknown":9}]}}`, `{"schedule":{"installments":[{"sequence":"bad"}]}}`} {
		t.Run(raw, func(t *testing.T) {
			var old struct {
				Schedule *model.FinancingSchedule `json:"schedule,omitempty"`
			}
			var got struct {
				Schedule *financingScheduleRequest `json:"schedule,omitempty"`
			}
			oldErr := binding.JSON.Bind(httptest.NewRequest("POST", "/", strings.NewReader(raw)), &old)
			err := binding.JSON.Bind(httptest.NewRequest("POST", "/", strings.NewReader(raw)), &got)
			require.Equal(t, oldErr == nil, err == nil)
			if oldErr == nil {
				require.Equal(t, old.Schedule, got.Schedule.input())
			}
		})
	}
}
