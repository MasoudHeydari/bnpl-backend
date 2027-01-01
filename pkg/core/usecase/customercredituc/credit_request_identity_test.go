package customercredituc

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestClassifyCreditRequestIdentity(t *testing.T) {
	t.Parallel()

	const nationalCode = "0012345678"
	request := model.CreditRequest{ExternalCustomerID: model.ExternalCustomerID{1}, NationalCode: nationalCode}
	reply := func(customer model.ExternalCustomerID, status extcustomer.Status, code *string) extcustomer.ResolveBySubjectOutput {
		return extcustomer.ResolveBySubjectOutput{ExternalCustomerID: customer, Status: status, NationalCode: code}
	}
	const active = extcustomer.ActiveStatus
	noReply := extcustomer.ResolveBySubjectOutput{}
	cases := []struct {
		name  string
		reply extcustomer.ResolveBySubjectOutput
		err   error
		want  creditRequestIdentityState
	}{
		{"current", reply(request.ExternalCustomerID, active, new(nationalCode)), nil, creditRequestIdentityValid},
		{"absent", reply(request.ExternalCustomerID, active, nil), nil, creditRequestIdentityEvidenceMissing},
		{"changed customer", reply(model.ExternalCustomerID{2}, active, new(nationalCode)), nil, creditRequestIdentityMismatch},
		{"changed evidence", reply(request.ExternalCustomerID, active, new("1000000014")), nil, creditRequestIdentityMismatch},
		{"not found", noReply, cerr.ResourceNotFound(errors.New("synthetic")), creditRequestIdentityMismatch},
		{"unavailable", noReply, cerr.ServiceUnavailable(errors.New("synthetic")), creditRequestIdentityRetry},
		{"invalid upstream", noReply, cerr.InternalError(extcustomer.ErrInvalidSubjectReference), creditRequestIdentityInvalidReply},
		{"present but empty", reply(request.ExternalCustomerID, active, new("")), nil, creditRequestIdentityInvalidReply},
		{"missing customer ID", reply(model.ExternalCustomerID{}, active, nil), nil, creditRequestIdentityInvalidReply},
		{"suspended with claimed evidence", reply(request.ExternalCustomerID, extcustomer.SuspendedStatus, new(nationalCode)), nil, creditRequestIdentityInvalidReply},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := classifyCreditRequestIdentity(request, tc.reply, tc.err)
			require.Equal(t, tc.want, got)
			switch tc.want {
			case creditRequestIdentityInvalidReply:
				require.ErrorIs(t, err, extcustomer.ErrInvalidSubjectReference)
				require.True(t, cerr.IsCode(err, cerr.CodeInternalError), "%v", err)

			case creditRequestIdentityRetry:
				require.ErrorIs(t, err, tc.err)

			default:
				require.NoError(t, err)
			}
		})
	}
}
