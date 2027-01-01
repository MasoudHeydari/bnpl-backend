package repaymentreminderuc_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/shortlinkdestination"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentreminderuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/shortlinkuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

// managedPolicyFixture satisfies the mandatory Runtime requirement with an
// explicit fixture seeded with the compiled ordinary reminder windows.
func managedPolicyFixture(t *testing.T, clk adapterclock.Fixed) *policymanagementuc.Runtime {
	t.Helper()

	return managedpolicyfixture.NewRuntime(t, clk, managedpolicyfixture.WithReminder())
}

func TestNew_RequiresManagedPolicyRuntimeAndDefaultNotice(t *testing.T) {
	t.Parallel()

	clk := adapterclock.NewFixed(time.Date(2026, time.July, 22, 12, 0, 0, 0, time.UTC), time.UTC)
	checkoutPolicies, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)

	policy, err := shortlinkdestination.New([]string{"app.example"})
	require.NoError(t, err)

	pool := mock.NewPool(t)
	links, err := shortlinkuc.New(
		pool,
		mock.NewShortLink(t),
		policy,
		clk,
		uuidgen.New(),
		metricsnoop.New(),
	)
	require.NoError(t, err)

	construct := func(runtime *policymanagementuc.Runtime, notice repaymentreminderuc.DefaultNoticeEvaluator) (*repaymentreminderuc.UseCase, error) {
		return repaymentreminderuc.New(
			pool,
			mock.NewInstallment(t),
			mock.NewContract(t),
			mock.NewRepaymentReminder(t),
			mock.NewPaymentAttempt(t),
			mock.NewDecision(t),
			checkoutPolicies,
			mock.NewOutbox(t),
			links,
			clk,
			uuidgen.New(),
			metricsnoop.New(),
			"notification.commands.v1",
			"dpay.ir",
			"https://app.example/repayments",
			10,
			runtime,
			notice,
		)
	}

	_, err = construct(nil, stubDefaultNotice{})
	require.ErrorContains(t, err, "managed policy runtime is required")

	_, err = construct(&policymanagementuc.Runtime{}, stubDefaultNotice{})
	require.ErrorContains(t, err, "managed policy runtime is required")

	runtime := managedPolicyFixture(t, clk)
	_, err = construct(runtime, nil)
	require.ErrorContains(t, err, "default notice evaluator is required")

	var typedNil *stubDefaultNotice
	_, err = construct(runtime, typedNil)
	require.ErrorContains(t, err, "default notice evaluator is required")

	uc, err := construct(runtime, stubDefaultNotice{})
	require.NoError(t, err)
	require.NotNil(t, uc)
}
