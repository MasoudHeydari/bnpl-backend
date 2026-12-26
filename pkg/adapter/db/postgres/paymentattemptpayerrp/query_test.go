package paymentattemptpayerrp

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Validation must reject bad input before touching the database, so a nil
// connection proves no query is attempted.
var noConn *postgres.Conn

func validPayer() model.PaymentAttemptPayer {
	return model.PaymentAttemptPayer{
		PaymentAttemptID:  model.PaymentAttemptID(uuid.New()),
		PayerType:         model.BusinessPartnerPayerType,
		BusinessPartnerID: model.BusinessPartnerID(uuid.New()),
		MembershipID:      model.BusinessPartnerMembershipID(uuid.New()),
		ActorSubjectID:    model.SubjectID(uuid.New()),
		CreatedAt:         time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC),
	}
}

func TestCreate_RejectsInvalidPayer(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*model.PaymentAttemptPayer)
	}{
		{"missing attempt", func(p *model.PaymentAttemptPayer) { p.PaymentAttemptID = model.PaymentAttemptID{} }},
		{"customer payer is not recorded", func(p *model.PaymentAttemptPayer) { p.PayerType = model.CustomerPayerType }},
		{"missing partner", func(p *model.PaymentAttemptPayer) { p.BusinessPartnerID = model.BusinessPartnerID{} }},
		{"missing membership", func(p *model.PaymentAttemptPayer) { p.MembershipID = model.BusinessPartnerMembershipID{} }},
		{"missing actor", func(p *model.PaymentAttemptPayer) { p.ActorSubjectID = model.SubjectID{} }},
		{"missing created_at", func(p *model.PaymentAttemptPayer) { p.CreatedAt = time.Time{} }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payer := validPayer()
			tc.mutate(&payer)

			_, err := Create(context.Background(), noConn, payer)
			require.ErrorIs(t, err, model.ErrInvalidPaymentAttemptPayer)
			require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
		})
	}
}
