package grpc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	customerv1 "github.com/parstis/bnpl-backend/gen/proto/customer/reference/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type recordingSubjectReference struct {
	customerv1.CustomerReferenceServiceClient
	request  *customerv1.ResolveCustomerBySubjectRequest
	metadata metadata.MD
	reply    *customerv1.ResolveCustomerBySubjectResponse
}

func (f *recordingSubjectReference) ResolveCustomerBySubject(
	ctx context.Context,
	in *customerv1.ResolveCustomerBySubjectRequest,
	_ ...grpcclient.CallOption,
) (*customerv1.ResolveCustomerBySubjectResponse, error) {
	f.request = in
	f.metadata, _ = metadata.FromOutgoingContext(ctx)

	return f.reply, nil
}

func TestResolveBySubjectUsesTrustedSubjectAndPreservesLeadingZero(t *testing.T) {
	t.Parallel()

	subject := model.ExternalSubjectID(uuid.New())
	customer := uuid.New()
	code := "0100000005"
	fake := &recordingSubjectReference{reply: &customerv1.ResolveCustomerBySubjectResponse{
		CustomerId: customer.String(), Status: customerv1.CustomerStatus_CUSTOMER_STATUS_ACTIVE, NationalCode: &code,
	}}
	client, err := newClient(fake, time.Second, cbnoop.New(), lognoop.New())
	require.NoError(t, err)

	out, err := client.ResolveBySubject(withTestCorrelation(t.Context()), extcustomer.ResolveBySubjectInput{SubjectID: subject})
	require.NoError(t, err)
	require.Equal(t, subject.String(), fake.request.GetSubjectId())
	require.Equal(t, []string{"corr-test"}, fake.metadata.Get("x-correlation-id"))
	require.Empty(t, fake.metadata.Get("authorization"))
	require.Equal(t, customer, out.ExternalCustomerID.UUID())
	require.Equal(t, extcustomer.ActiveStatus, out.Status)
	require.NotNil(t, out.NationalCode)
	require.Equal(t, code, *out.NationalCode)
}

func TestSubjectReferenceDistinguishesAbsentFromMalformedEvidence(t *testing.T) {
	t.Parallel()

	res := &customerv1.ResolveCustomerBySubjectResponse{
		CustomerId: uuid.NewString(),
		Status:     customerv1.CustomerStatus_CUSTOMER_STATUS_ACTIVE,
	}
	out, err := toSubjectReference(res)
	require.NoError(t, err)
	require.Nil(t, out.NationalCode)

	for _, code := range []string{"", "01234", "۰۱۰۰۰۰۰۰۰۵", "010000000x"} {
		res.NationalCode = &code
		_, err := toSubjectReference(res)
		require.True(t, cerr.IsCode(err, cerr.CodeInternalError), "%v", err)
	}

	code := "0100000005"
	res.Status = customerv1.CustomerStatus_CUSTOMER_STATUS_SUSPENDED
	res.NationalCode = &code
	_, err = toSubjectReference(res)
	require.True(t, cerr.IsCode(err, cerr.CodeInternalError), "%v", err)
}
