package v3

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
)

func TestConfiguredCollectionsKeepsExactReferenceAndSafeFee(t *testing.T) {
	ref := policy.Ref{ID: "managed", Version: "9"}
	p, err := NewConfigured(ref, time.UTC, json.RawMessage(`{"default_after_days":30,"late_fee_rate_numerator":100000}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.ID() != ref.ID || p.Version() != ref.Version || p.Configuration().DefaultAfterDays != 30 {
		t.Fatal("wrong configured terms")
	}
	if got := p.LateFee(math.MaxUint64); got != math.MaxUint64 {
		t.Fatalf("overflow: %d", got)
	}
	zero, err := NewConfigured(ref, time.UTC, json.RawMessage(`{"default_after_days":0,"late_fee_rate_numerator":0}`))
	if err != nil || zero.LateFee(10000000) != 0 {
		t.Fatalf("zero fee not supported: %v", err)
	}
}
