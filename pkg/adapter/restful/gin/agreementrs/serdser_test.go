package agreementrs

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestMerchantLegalEvidenceIsNotSerializedInAgreementViews(t *testing.T) {
	agreement := model.Agreement{
		AgreementType: model.MerchantCooperationAgreementType,
		PartySnapshot: json.RawMessage(`{"schema":1,"name":"private-legal-name","counterparty":{"merchant_legal":{"national_code":"0012345678","national_identifier":"00123456789","legal_address":"private-address","postal_code":"1234500000","evidence_reference":"private-evidence"}}}`),
	}
	for _, admin := range []bool{false, true} {
		item, err := json.Marshal(toAgreementResponse(agreement, admin))
		require.NoError(t, err)
		list, err := json.Marshal(toAgreementResponses([]model.Agreement{agreement}, admin))
		require.NoError(t, err)
		for _, secret := range []string{"private-legal-name", "0012345678", "00123456789", "private-address", "1234500000", "private-evidence", "merchant_legal"} {
			require.NotContains(t, string(item), secret)
			require.NotContains(t, string(list), secret)
		}
	}

	legacy := model.Agreement{
		AgreementType: model.MerchantCooperationAgreementType,
		PartySnapshot: json.RawMessage(`{"schema":1,"name":"historical"}`),
	}
	require.JSONEq(t, string(legacy.PartySnapshot), string(agreementPartyProjection(legacy)))
}
