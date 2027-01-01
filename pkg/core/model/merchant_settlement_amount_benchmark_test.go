package model

import "testing"

func BenchmarkMerchantSettlementArithmetic(b *testing.B) {
	const gross uint64 = 100_000_001
	shares := []RateBPS{2_500, 3_000, 4_500}

	b.ReportAllocs()

	for b.Loop() {
		commission, err := ApplyBPS(gross, 975)
		if err != nil {
			b.Fatal(err)
		}

		net, err := NetFromGrossAndCommission(gross, commission)
		if err != nil {
			b.Fatal(err)
		}

		parts, err := AllocateByShareBPS(net, shares)
		if err != nil {
			b.Fatal(err)
		}

		if len(parts) != len(shares) || parts[0]+parts[1]+parts[2] != net {
			b.Fatal("settlement share total differs from net amount")
		}
	}
}
