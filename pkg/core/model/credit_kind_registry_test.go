package model

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuiltInCreditKindsAreRegisteredAndEnabled(t *testing.T) {
	t.Parallel()

	for _, kind := range []CreditKind{PayInInstallmentsCreditKind, PayNextMonthCreditKind} {
		def, ok := LookupCreditKind(kind)
		require.True(t, ok)
		require.True(t, def.Enabled)
		require.True(t, kind.IsValid())
		require.True(t, kind.IsEnabled())
	}

	require.False(t, CreditKind("pay_in_4").IsValid())
	require.False(t, CreditKind("").IsValid())
}

func TestRegisterCreditKind(t *testing.T) {
	t.Parallel()

	const kind = CreditKind("registry_test_kind")

	require.NoError(t, RegisterCreditKind(CreditKindDefinition{
		Code:                     kind,
		DisplayName:              "Registry test kind",
		RequiresEvaluatorVersion: true,
	}))

	require.True(t, kind.IsValid(), "registered kinds are valid for persistence")
	require.False(t, kind.IsEnabled(), "registration alone never activates financing")

	var scanned CreditKind
	require.NoError(t, scanned.Scan(string(kind)))
	require.Equal(t, kind, scanned)

	err := RegisterCreditKind(CreditKindDefinition{Code: kind, DisplayName: "again"})
	require.True(t, errors.Is(err, ErrCreditKindAlreadyRegistered))

	require.Error(t, RegisterCreditKind(CreditKindDefinition{Code: "Bad-Code", DisplayName: "x"}))
	require.Error(t, RegisterCreditKind(CreditKindDefinition{Code: "no_display_name", DisplayName: " "}))

	codes := make([]CreditKind, 0)
	for _, def := range RegisteredCreditKinds() {
		codes = append(codes, def.Code)
	}

	require.Contains(t, codes, PayInInstallmentsCreditKind)
	require.Contains(t, codes, PayNextMonthCreditKind)
	require.Contains(t, codes, kind)
	require.IsIncreasing(t, codesAsStrings(codes))
}

func codesAsStrings(codes []CreditKind) []string {
	out := make([]string, len(codes))
	for i, code := range codes {
		out[i] = string(code)
	}

	return out
}
