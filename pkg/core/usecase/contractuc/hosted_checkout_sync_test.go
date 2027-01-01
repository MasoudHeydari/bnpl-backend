package contractuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type recordingHostedSync struct {
	tx repo.Tx
	id model.ContractID
	at time.Time
}

func (s *recordingHostedSync) ApplyPaymentPendingContractExpired(_ context.Context, tx repo.Tx, id model.ContractID, now time.Time) error {
	s.tx = tx
	s.id = id
	s.at = now

	return errors.New("synchronizer returned a transactional error")
}

func TestHostedCheckoutExpiryLinkRequiresPublicationBinding(t *testing.T) {
	t.Parallel()

	link := NewHostedCheckoutExpiryLink()
	ctx := context.Background()
	tx := mock.NewTx(t)
	id := model.ContractID(uuid.New())
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	require.ErrorIs(t, link.Validate(), errHostedCheckoutExpiryUnbound)
	require.ErrorIs(t, link.ApplyPaymentPendingContractExpired(ctx, tx, id, now), errHostedCheckoutExpiryUnbound)
	require.Error(t, link.Bind(nil))
	require.Error(t, link.Bind((*recordingHostedSync)(nil)))
	require.Error(t, link.Bind(link))

	sync := &recordingHostedSync{}
	require.NoError(t, link.Bind(sync))
	require.NoError(t, link.Validate())
	require.Error(t, link.Bind(&recordingHostedSync{}))
	require.ErrorContains(t, link.ApplyPaymentPendingContractExpired(ctx, tx, id, now), "transactional error")
	require.Same(t, tx, sync.tx)
	require.Equal(t, id, sync.id)
	require.Equal(t, now, sync.at)
}
