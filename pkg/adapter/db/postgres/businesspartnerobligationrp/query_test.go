package businesspartnerobligationrp

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// Validation must reject bad input before touching the database, so a nil
// connection proves no query is attempted.
var noConn *postgres.Conn

func TestGetContractLink_RejectsMissingIdentity(t *testing.T) {
	_, err := GetContractLink(
		context.Background(),
		noConn,
		model.BusinessPartnerID{},
		model.ContractID(uuid.New()),
	)
	require.ErrorIs(t, err, model.ErrInvalidBusinessPartnerContractLink)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
}

func TestListContractLinks_RejectsMissingPartner(t *testing.T) {
	_, err := ListContractLinks(
		context.Background(),
		noConn,
		model.BusinessPartnerID{},
		pagination.KeysetRequest{},
	)
	require.ErrorIs(t, err, model.ErrInvalidBusinessPartnerContractLink)
}

func TestListContractLinks_RejectsInvalidCursor(t *testing.T) {
	_, err := ListContractLinks(
		context.Background(),
		noConn,
		model.BusinessPartnerID(uuid.New()),
		pagination.KeysetRequest{AfterID: "not-a-uuid", AfterCreatedAt: "2026-03-15T12:00:00Z"},
	)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "got %v", err)
}

// The derived link must never filter on current membership or guarantee
// status: terminated memberships and expired guarantees stay payable.
func TestLinkSQL_DoesNotGateOnCurrentStatus(t *testing.T) {
	require.NotContains(t, linkFrom, "m.status")
	require.NotContains(t, linkFrom, "valid_to")
	require.Contains(t, linkFrom, "'expired'")
	require.Contains(t, linkFrom, "'terminated'")

	// Only contract statuses that financed something carry an obligation.
	require.ElementsMatch(
		t,
		[]string{"active", "canceling", "defaulted", "completed"},
		statusStrings(),
	)
	require.False(t, strings.Contains(linkColumns, "credit_account"))
}
